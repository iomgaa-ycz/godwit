package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
)

type route struct {
	id      string
	browser bool
}

func readContract(root fs.FS) (report, error) {
	content, err := readFile(root, "admin/openapi.yaml")
	if err != nil {
		return report{}, err
	}
	var document admin.Document
	if err := yaml.Unmarshal(content, &document); err != nil {
		return report{}, fmt.Errorf("parse admin/openapi.yaml: %w", err)
	}
	want, routes, err := sdkOperations(document)
	if err != nil {
		return report{}, err
	}
	if want.Passed, err = sdkCases(root, document, routes); err != nil {
		return report{}, err
	}
	if want.Scenarios, err = scenarios(root); err != nil {
		return report{}, err
	}
	if len(want.Operations) == 0 || len(want.Passed) == 0 || len(want.Scenarios) == 0 {
		return report{}, errors.New("the contract has no operations, no cases or no scenarios")
	}
	return want, nil
}

func sdkOperations(document admin.Document) (report, map[string]route, error) {
	want := report{Operations: map[string]operation{}}
	routes := map[string]route{}
	codes := map[string]bool{}
	for pattern, methods := range document.Paths {
		for method, declared := range methods {
			method = strings.ToUpper(method)
			if declared.ID == "" {
				return report{}, nil, fmt.Errorf("%s %s has no operationId", method, pattern)
			}
			routes[method+" "+pattern] = route{declared.ID, declared.BrowserOnly}
			if declared.BrowserOnly {
				continue
			}
			if _, ok := want.Operations[declared.ID]; ok {
				return report{}, nil, fmt.Errorf("operationId %s is declared twice", declared.ID)
			}
			query := []string{}
			for _, parameter := range declared.Parameters {
				if parameter.In == "query" {
					query = append(query, parameter.Name)
				}
			}
			slices.Sort(query)
			want.Operations[declared.ID] = operation{Method: method, Path: pattern, Query: query}
			for _, code := range declared.Reasons {
				codes[code] = true
			}
		}
	}
	want.ReasonCodes = slices.Sorted(maps.Keys(codes))
	return want, routes, nil
}

func sdkCases(root fs.FS, document admin.Document, routes map[string]route) ([]string, error) {
	patterns := slices.Collect(maps.Keys(document.Paths))
	var ids []string
	err := eachIdentified(root, "admin/cases", func(name string, content []byte) error {
		var item admintest.Case
		if err := json.Unmarshal(content, &item); err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		pattern, ok := admintest.Resolve(patterns, item.Request.Path)
		declared, known := routes[item.Request.Method+" "+pattern]
		if !ok || !known {
			return fmt.Errorf("%s: %s %s is not in the contract", name, item.Request.Method, item.Request.Path)
		}
		if !item.BrowserOnly && !declared.browser {
			ids = append(ids, item.ID)
		}
		return nil
	})
	return ids, err
}

func scenarios(root fs.FS) ([]string, error) {
	var ids []string
	err := eachIdentified(root, "sdk/scenarios", func(name string, _ []byte) error {
		ids = append(ids, strings.TrimSuffix(path.Base(name), ".json"))
		return nil
	})
	return ids, err
}

func eachIdentified(root fs.FS, directory string, visit func(string, []byte) error) error {
	names, err := fs.Glob(root, directory+"/*.json")
	if err != nil {
		return fmt.Errorf("list %s: %w", directory, err)
	}
	for _, name := range names {
		content, err := readFile(root, name)
		if err != nil {
			return err
		}
		var identity struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(content, &identity); err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		if identity.ID != strings.TrimSuffix(path.Base(name), ".json") {
			return fmt.Errorf("%s: id %q does not match the file name", name, identity.ID)
		}
		if err := visit(name, content); err != nil {
			return err
		}
	}
	return nil
}
