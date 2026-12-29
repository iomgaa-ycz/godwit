package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

type object = map[string]any

const schemaPrefix = "#/components/schemas/"

var (
	handwritten = []string{"CallPathItem", "Capabilities", "CodexLoginModel"}
	usedByHand  = []string{"CallPathAttempt", "CallPathWait", "CallPathSkip", "CapabilitiesActor", "CapabilitiesFeatures"}

	hoistedNames = map[string]string{
		"CodexLoginRequestModel": "CodexLoginModel",
		"CountersCounter":        "Counter",
		"PresetsPreset":          "Preset",
	}
	annotations = []string{
		"additionalProperties", "const", "enum", "exclusiveMinimum", "format", "maxItems", "maxLength", "maxProperties",
		"maximum", "minItems", "minLength", "minimum", "pattern", "propertyNames", "unevaluatedProperties",
	}
)

type normalizer struct {
	schemas object
	done    map[string]bool
	marks   marks
}

type marks struct {
	raw      map[string]bool
	nullable map[string][]string
}

func readContract(path string) (object, error) {
	content, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read the contract: %w", err)
	}
	var document object
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("parse the contract: %w", err)
	}
	return document, nil
}

func normalize(document object) (marks, error) {
	schemas := at(at(document, "components"), "schemas")
	n := &normalizer{schemas: schemas, done: map[string]bool{}, marks: marks{map[string]bool{}, map[string][]string{}}}
	roots := slices.Clone(usedByHand)
	paths := at(document, "paths")
	for path, methods := range paths {
		for method, value := range methods.(object) {
			operation, ok := value.(object)
			if !ok || operation["x-browser-only"] == true {
				delete(methods.(object), method)
				continue
			}
			answer := refName(bodySchema(at(at(operation, "responses"), "200")))
			if answer == "" {
				return marks{}, fmt.Errorf("%s %s: the 200 answer is not a named schema", method, path)
			}
			n.marks.raw[answer] = true
			roots = append(roots, answer)
			if request := refName(bodySchema(at(operation, "requestBody"))); len(at(at(schemas, request), "properties")) > 1 {
				roots = append(roots, request)
				n.marks.nullable[request] = nullableChanges(at(schemas, request))
			}
			delete(operation, "requestBody")
			operation["responses"] = object{"default": object{"description": ""}}
			for _, parameter := range list(operation["parameters"]) {
				if err := n.schema(at(parameter.(object), "schema"), ""); err != nil {
					return marks{}, fmt.Errorf("%s %s: %w", method, path, err)
				}
				describe(parameter.(object), at(parameter.(object), "schema"))
			}
		}
	}
	keep := map[string]bool{}
	for _, name := range roots {
		if err := n.reach(name, keep); err != nil {
			return marks{}, err
		}
	}
	maps.DeleteFunc(schemas, func(name string, _ any) bool { return !keep[name] })
	document["components"] = object{"schemas": schemas}
	delete(document, "security")
	return n.marks, nil
}

func nullableChanges(request object) []string {
	if request["minProperties"] == nil {
		return nil
	}
	var names []string
	for name, value := range at(request, "properties") {
		property := value.(object)
		for _, member := range slices.Concat(list(property["type"]), list(property["oneOf"])) {
			variant, _ := member.(object)
			if member == "null" || variant["type"] == "null" {
				names = append(names, name)
			}
		}
	}
	return names
}

func (n *normalizer) component(name string) error {
	if n.done[name] || slices.Contains(handwritten, name) {
		return nil
	}
	n.done[name] = true
	schema := at(n.schemas, name)
	if schema["additionalProperties"] == true && schema["properties"] != nil {
		n.marks.raw[name] = true
	}
	if err := n.schema(schema, strings.TrimSuffix(name, "Fields")); err != nil {
		return fmt.Errorf("schema %s: %w", name, err)
	}
	return nil
}

func (n *normalizer) schema(schema object, name string) error {
	if target := refName(schema); target != "" {
		if scalar := at(n.schemas, target); scalar["type"] == "string" {
			delete(schema, "$ref")
			schema["type"] = "string"
		}
		return nil
	}
	if err := n.merge(schema); err != nil {
		return err
	}
	if err := n.union(schema); err != nil {
		return err
	}
	if value, ok := schema["const"]; ok {
		schema["enum"] = []any{value}
	}
	if values := list(schema["enum"]); values != nil {
		if err := enumeration(schema, values); err != nil {
			return err
		}
	}
	if values, ok := schema["additionalProperties"].(object); ok {
		if err := n.schema(values, ""); err != nil {
			return err
		}
	} else {
		delete(schema, "additionalProperties")
	}
	for _, key := range annotations {
		if key != "additionalProperties" {
			delete(schema, key)
		}
	}
	if items, ok := schema["items"].(object); ok {
		if err := n.child(schema, "items", items, singular(name)); err != nil {
			return err
		}
	}
	required := list(schema["required"])
	for property, value := range at(schema, "properties") {
		child := value.(object)
		if err := n.child(at(schema, "properties"), property, child, name+pascal(property)); err != nil {
			return fmt.Errorf("%s: %w", property, err)
		}
		if kinds := list(child["type"]); kinds != nil && !slices.Contains(required, any(property)) {
			child["type"] = slices.DeleteFunc(kinds, func(kind any) bool { return kind == "null" })[0]
		}
	}
	return nil
}

func (n *normalizer) child(parent object, key string, child object, name string) error {
	if renamed, ok := hoistedNames[name]; ok {
		name = renamed
	}
	if slices.Contains(handwritten, name) {
		n.schemas[name] = object{"type": "object"}
		parent[key] = object{"$ref": schemaPrefix + name}
		return nil
	}
	if err := n.schema(child, name); err != nil {
		return err
	}
	if child["properties"] == nil {
		return nil
	}
	if _, taken := n.schemas[name]; taken {
		return fmt.Errorf("the name %s is taken", name)
	}
	n.done[name] = true
	n.schemas[name] = maps.Clone(child)
	reference := object{"$ref": schemaPrefix + name}
	switch kind := child["type"].(type) {
	case string:
		parent[key] = reference
	case []any:
		n.schemas[name].(object)["type"] = "object"
		parent[key] = object{"oneOf": []any{reference, object{"type": "null"}}, "description": child["description"]}
	default:
		return fmt.Errorf("unexpected type %v", kind)
	}
	return nil
}

func (n *normalizer) merge(schema object) error {
	members := list(schema["allOf"])
	delete(schema, "allOf")
	for _, value := range members {
		member := value.(object)
		if member["if"] != nil {
			continue
		}
		if target := refName(member); target != "" {
			if err := n.component(target); err != nil {
				return err
			}
			member = at(n.schemas, target)
			if member["properties"] == nil {
				schema["$ref"] = schemaPrefix + target
				return nil
			}
		}
		schema["type"] = "object"
		properties := maps.Clone(at(member, "properties"))
		maps.Copy(properties, at(schema, "properties"))
		schema["properties"] = properties
		schema["required"] = append(list(schema["required"]), list(member["required"])...)
	}
	return nil
}

func (n *normalizer) union(schema object) error {
	members := list(schema["oneOf"])
	if members == nil {
		return nil
	}
	nullable, texts := false, 0
	var rest []object
	for _, value := range members {
		member := value.(object)
		if member["type"] == "null" {
			nullable = true
			continue
		}
		if err := n.schema(member, ""); err != nil {
			return err
		}
		if member["type"] == "string" {
			texts++
		}
		rest = append(rest, member)
	}
	switch {
	case len(rest) == 0:
		return errors.New("empty union")
	case len(rest) == 1 && refName(rest[0]) != "" && nullable:
		return nil
	case len(rest) > 1 && texts < len(rest):
		return errors.New("this union needs a handwritten type")
	}
	delete(schema, "oneOf")
	for key, value := range rest[0] {
		if key != "description" {
			schema[key] = value
		}
	}
	describe(schema, rest[0])
	if nullable {
		schema["type"] = []any{schema["type"], "null"}
	}
	return nil
}

func enumeration(schema object, values []any) error {
	var words []string
	kind, nullable := "", false
	for _, value := range values {
		switch typed := value.(type) {
		case nil:
			nullable = true
		case bool:
			kind = "boolean"
		case string:
			kind = "string"
			words = append(words, typed)
		default:
			return fmt.Errorf("unexpected enum value %v", value)
		}
	}
	schema["type"] = kind
	if nullable {
		schema["type"] = []any{kind, "null"}
	}
	if len(words) > 0 {
		text, _ := schema["description"].(string)
		schema["description"] = strings.TrimSpace(sentence(text) + " One of " + strings.Join(words, ", ") + ".")
	}
	return nil
}

func describe(target, source object) {
	if target["description"] == nil {
		target["description"] = ""
	}
	text, _ := source["description"].(string)
	target["description"] = strings.TrimSpace(sentence(target["description"].(string)) + " " + text)
}

func (n *normalizer) reach(name string, keep map[string]bool) error {
	if keep[name] || name == "" {
		return nil
	}
	keep[name] = true
	if slices.Contains(handwritten, name) {
		n.schemas[name] = object{"type": "object"}
		return nil
	}
	if err := n.component(name); err != nil {
		return err
	}
	return n.walk(n.schemas[name], keep)
}

func (n *normalizer) walk(value any, keep map[string]bool) error {
	switch typed := value.(type) {
	case object:
		if err := n.reach(refName(typed), keep); err != nil {
			return err
		}
		return n.walk(slices.Collect(maps.Values(typed)), keep)
	case []any:
		for _, item := range typed {
			if err := n.walk(item, keep); err != nil {
				return err
			}
		}
	}
	return nil
}

func at(value object, key string) object {
	child, _ := value[key].(object)
	return child
}

func list(value any) []any {
	items, _ := value.([]any)
	return items
}

func bodySchema(body object) object {
	return at(at(at(body, "content"), "application/json"), "schema")
}

func refName(schema object) string {
	target, _ := schema["$ref"].(string)
	return strings.TrimPrefix(target, schemaPrefix)
}

func sentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text != "" && !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

func singular(name string) string {
	if stem, ok := strings.CutSuffix(name, "ies"); ok {
		return stem + "y"
	}
	return strings.TrimSuffix(name, "s")
}

func pascal(name string) string {
	var joined strings.Builder
	for _, part := range strings.Split(name, "_") {
		joined.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return joined.String()
}
