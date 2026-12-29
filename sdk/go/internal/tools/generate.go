package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oapi-codegen/oapi-codegen/v2/pkg/codegen"
	"mvdan.cc/gofumpt/format"
)

const (
	fileHeader = "// Code generated from api/admin/openapi.yaml by make -C sdk/go gen; DO NOT EDIT.\n\npackage godwit\n\nimport \"encoding/json\"\n"
	docWidth   = 96
)

func generate(document object) ([]byte, error) {
	marks, err := normalize(document)
	if err != nil {
		return nil, fmt.Errorf("normalize the contract: %w", err)
	}
	source, err := generateModels(document)
	if err != nil {
		return nil, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), "models.go", source, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse the generated models: %w", err)
	}
	containers := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		if spec, ok := node.(*ast.TypeSpec); ok {
			_, containers[spec.Name.Name] = spec.Type.(*ast.MapType)
		}
		return true
	})
	var out strings.Builder
	out.WriteString(fileHeader)
	for _, declaration := range file.Decls {
		declared, ok := declaration.(*ast.GenDecl)
		if !ok {
			return nil, errors.New("the generator produced a function; normalize the schema that needs it")
		}
		if declared.Tok == token.IMPORT {
			continue
		}
		for _, item := range declared.Specs {
			spec, ok := item.(*ast.TypeSpec)
			if !ok {
				return nil, errors.New("the generator produced a constant; normalize the schema that needs it")
			}
			if err := writeType(&out, declared, spec, marks, containers); err != nil {
				return nil, fmt.Errorf("type %s: %w", spec.Name.Name, err)
			}
		}
	}
	formatted, err := format.Source([]byte(out.String()), format.Options{LangVersion: "go1.24", ModulePath: "github.com/iomgaa-ycz/godwit/sdk/go"})
	if err != nil {
		return nil, fmt.Errorf("format the generated types: %w", err)
	}
	return formatted, nil
}

func generateModels(document object) (string, error) {
	content, err := json.Marshal(document)
	if err != nil {
		return "", fmt.Errorf("encode the normalized contract: %w", err)
	}
	spec, err := openapi3.NewLoader().LoadFromData(content)
	if err != nil {
		return "", fmt.Errorf("load the normalized contract: %w", err)
	}
	source, err := codegen.Generate(spec, codegen.Configuration{
		PackageName: "godwit",
		Generate:    codegen.GenerateOptions{Models: true},
		OutputOptions: codegen.OutputOptions{
			SkipPrune:             true,
			ExcludeSchemas:        handwritten,
			NameNormalizer:        string(codegen.NameNormalizerFunctionToCamelCaseWithInitialisms),
			AdditionalInitialisms: []string{"BYOK", "CIDRs", "RPM"},
			TypeMapping: &codegen.TypeMapping{
				Number:  codegen.FormatMapping{Default: codegen.SimpleTypeSpec{Type: "float64"}},
				Integer: codegen.FormatMapping{Default: codegen.SimpleTypeSpec{Type: "int64"}},
			},
		},
	})
	if err != nil {
		return "", fmt.Errorf("generate the models: %w", err)
	}
	return source, nil
}

func writeType(out *strings.Builder, declared *ast.GenDecl, spec *ast.TypeSpec, marks marks, containers map[string]bool) error {
	out.WriteString("\n")
	name := spec.Name.Name
	writeDoc(out, "", strings.Replace(declared.Doc.Text(), "defines model for "+name+".", "is an object of the management API.", 1))
	body, ok := spec.Type.(*ast.StructType)
	if !ok {
		assign := ""
		if spec.Assign.IsValid() {
			assign = "= "
		}
		fmt.Fprintf(out, "type %s %s%s\n", name, assign, types.ExprString(spec.Type))
		return nil
	}
	described := false
	var fields strings.Builder
	for _, field := range body.Fields.List {
		if len(field.Names) != 1 || field.Tag == nil {
			return errors.New("unexpected field form")
		}
		name := field.Names[0].Name
		if text := strings.TrimSpace(strings.TrimPrefix(field.Doc.Text(), name)); text != "" {
			if !described {
				out.WriteString("//\n")
				described = true
			}
			writeDoc(out, "  - ", name+": "+text)
		}
		kind, tag, err := fieldType(field, marks.nullable[spec.Name.Name], containers)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintf(&fields, "\t%s %s `%s`\n", name, kind, tag)
	}
	fmt.Fprintf(out, "type %s struct {\n%s", name, fields.String())
	if marks.raw[name] {
		out.WriteString("\n\tRaw json.RawMessage `json:\"-\"`\n")
	}
	out.WriteString("}\n")
	return nil
}

func fieldType(field *ast.Field, nullable []string, containers map[string]bool) (string, string, error) {
	text, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return "", "", fmt.Errorf("read the tag: %w", err)
	}
	name, options, _ := strings.Cut(reflect.StructTag(text).Get("json"), ",")
	optional := options == "omitempty"
	kind := field.Type
	container := false
	if pointer, ok := kind.(*ast.StarExpr); ok {
		switch target := pointer.X.(type) {
		case *ast.ArrayType, *ast.MapType:
			container = true
		case *ast.Ident:
			container = containers[target.Name]
		}
		if container {
			kind = pointer.X
		}
	}
	if _, open := kind.(*ast.MapType); !open && untyped(kind) {
		return "", "", errors.New("the type is not known")
	}
	switch {
	case slices.Contains(nullable, name):
		if pointer, ok := kind.(*ast.StarExpr); ok {
			kind = pointer.X
		}
		return "Optional[" + types.ExprString(kind) + "]", fmt.Sprintf(`json:"%s,omitzero"`, name), nil
	case optional:
		return types.ExprString(kind), fmt.Sprintf(`json:"%s,omitzero"`, name), nil
	case container:
		return types.ExprString(kind), fmt.Sprintf(`json:"%s" nullable:"true"`, name), nil
	}
	return types.ExprString(kind), fmt.Sprintf(`json:"%s"`, name), nil
}

func untyped(kind ast.Expr) bool {
	found := false
	ast.Inspect(kind, func(node ast.Node) bool {
		name, ok := node.(*ast.Ident)
		found = found || ok && name.Name == "any"
		return true
	})
	return found
}

func writeDoc(out *strings.Builder, bullet, text string) {
	line := "// " + bullet
	indent := "// " + strings.Repeat(" ", len(bullet))
	empty := true
	for _, word := range strings.Fields(text) {
		if !empty && len(line)+1+len(word) > docWidth {
			out.WriteString(line + "\n")
			line, empty = indent, true
		}
		if !empty {
			line += " "
		}
		line += word
		empty = false
	}
	out.WriteString(line + "\n")
}
