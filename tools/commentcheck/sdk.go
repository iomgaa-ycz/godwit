package main

import (
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strings"
)

const sdkDirectory = "sdk/go/"

var (
	generatedHeader  = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	docLine          = regexp.MustCompile(`^//(?:[ \t][^\r]*)?$`)
	spacedDirective  = regexp.MustCompile(`^//[ \t]*(?:\+build\b|[a-z0-9]+:[a-z0-9]|nolint\b)`)
	privateReference = regexp.MustCompile(`(?i)\bADR[-_ #]*[0-9]+`)
)

type sdkDocs struct {
	file   *ast.File
	groups map[*ast.CommentGroup]bool
}

func newSDKDocs(filename string, file *ast.File) *sdkDocs {
	if !strings.HasPrefix(filename, sdkDirectory) {
		return nil
	}
	docs := &sdkDocs{file: file, groups: map[*ast.CommentGroup]bool{}}
	private := strings.HasSuffix(filename, "_test.go") || file.Name.Name == "main" ||
		slices.Contains(strings.Split(path.Dir(filename), "/"), "internal")
	if private {
		return docs
	}
	docs.groups[file.Doc] = true
	for _, declaration := range file.Decls {
		switch declared := declaration.(type) {
		case *ast.FuncDecl:
			if declared.Name.IsExported() && exportedReceiver(declared.Recv) {
				docs.groups[declared.Doc] = true
			}
		case *ast.GenDecl:
			docs.addSpecs(declared)
		}
	}
	return docs
}

func (d *sdkDocs) addSpecs(declared *ast.GenDecl) {
	for _, item := range declared.Specs {
		switch spec := item.(type) {
		case *ast.TypeSpec:
			if spec.Name.IsExported() {
				d.groups[declared.Doc] = true
				d.groups[spec.Doc] = true
			}
		case *ast.ValueSpec:
			if slices.ContainsFunc(spec.Names, (*ast.Ident).IsExported) {
				d.groups[declared.Doc] = true
				d.groups[spec.Doc] = true
			}
		}
	}
}

func exportedReceiver(receiver *ast.FieldList) bool {
	if receiver == nil {
		return true
	}
	if len(receiver.List) != 1 {
		return false
	}
	expression := receiver.List[0].Type
	for {
		switch current := expression.(type) {
		case *ast.ParenExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.IndexListExpr:
			expression = current.X
		case *ast.Ident:
			return current.IsExported()
		default:
			return false
		}
	}
}

func (d *sdkDocs) allows(group *ast.CommentGroup, position token.Pos, raw string) bool {
	if d == nil || privateReference.MatchString(raw) || strings.Contains(raw, "\r") {
		return false
	}
	if position < d.file.Package && generatedHeader.MatchString(raw) {
		return true
	}
	return d.groups[group] && docLine.MatchString(raw) && !spacedDirective.MatchString(raw)
}
