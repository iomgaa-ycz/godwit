package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const contractURL = "contract.json"

type answer struct {
	Operation string          `json:"operation"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body"`
}

type verdict struct {
	Error string `json:"error"`
}

type validator struct {
	document object
	compiler *jsonschema.Compiler
	compiled map[string]*jsonschema.Schema
}

func validate(contract string, input io.Reader, output io.Writer) error {
	v, err := newValidator(contract)
	if err != nil {
		return err
	}
	decoder, encoder := json.NewDecoder(input), json.NewEncoder(output)
	for {
		var given answer
		if err := decoder.Decode(&given); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("read an answer: %w", err)
		}
		var result verdict
		if err := v.check(given); err != nil {
			result.Error = err.Error()
		}
		if err := encoder.Encode(result); err != nil {
			return fmt.Errorf("write a verdict: %w", err)
		}
	}
}

func newValidator(contract string) (*validator, error) {
	document, err := readContract(contract)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("convert the contract: %w", err)
	}
	resource, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("convert the contract: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	if err := compiler.AddResource(contractURL, resource); err != nil {
		return nil, fmt.Errorf("load the contract: %w", err)
	}
	return &validator{document: document, compiler: compiler, compiled: map[string]*jsonschema.Schema{}}, nil
}

func (v *validator) check(given answer) error {
	pointer, err := v.pointer(given.Operation, strconv.Itoa(given.Status))
	if err != nil {
		return err
	}
	schema := v.compiled[pointer]
	if schema == nil {
		if schema, err = v.compiler.Compile(contractURL + pointer); err != nil {
			return fmt.Errorf("compile %s: %w", pointer, err)
		}
		v.compiled[pointer] = schema
	}
	body, err := jsonschema.UnmarshalJSON(bytes.NewReader(given.Body))
	if err != nil {
		return fmt.Errorf("parse the body: %w", err)
	}
	return schema.Validate(body) //nolint:wrapcheck
}

func (v *validator) pointer(name, status string) (string, error) {
	for path, methods := range at(v.document, "paths") {
		for method, value := range methods.(object) {
			operation, ok := value.(object)
			if !ok || operation["operationId"] != name {
				continue
			}
			response := at(at(operation, "responses"), status)
			pointer := "#/paths/" + strings.ReplaceAll(path, "/", "~1") + "/" + method + "/responses/" + status
			if target, ok := response["$ref"].(string); ok {
				pointer = target
				response = at(at(at(v.document, "components"), "responses"), target[strings.LastIndex(target, "/")+1:])
			}
			if at(at(response, "content"), "application/json")["schema"] == nil {
				return "", fmt.Errorf("%s has no answer with status %s", name, status)
			}
			return pointer + "/content/application~1json/schema", nil
		}
	}
	return "", fmt.Errorf("unknown operation %s", name)
}
