package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
)

type operation struct {
	Method string   `json:"method"`
	Path   string   `json:"path"`
	Query  []string `json:"query"`
}

type report struct {
	Language    string               `json:"language"`
	Operations  map[string]operation `json:"operations"`
	ReasonCodes []string             `json:"reason_codes"`
	Passed      []string             `json:"passed"`
	Scenarios   []string             `json:"scenarios"`
	Skipped     map[string]string    `json:"skipped"`
}

func decodeReport(source io.Reader) (report, error) {
	decoder := json.NewDecoder(source)
	decoder.DisallowUnknownFields()
	var got report
	if err := decoder.Decode(&got); err != nil {
		return report{}, fmt.Errorf("decode: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return report{}, errors.New("content follows the report object")
	}
	if got.Language == "" {
		return report{}, errors.New("language is empty")
	}
	for name, absent := range map[string]bool{
		"operations":   got.Operations == nil,
		"reason_codes": got.ReasonCodes == nil,
		"passed":       got.Passed == nil,
		"scenarios":    got.Scenarios == nil,
		"skipped":      got.Skipped == nil,
	} {
		if absent {
			return report{}, fmt.Errorf("%s is missing", name)
		}
	}
	return got, nil
}

func compare(want, got report) []string {
	differences := compareSets("operation", slices.Collect(maps.Keys(want.Operations)), slices.Collect(maps.Keys(got.Operations)))
	for id, wanted := range want.Operations {
		actual, ok := got.Operations[id]
		if !ok {
			continue
		}
		if actual.Method != wanted.Method {
			differences = append(differences, fmt.Sprintf("operation %s: method %s, want %s", id, actual.Method, wanted.Method))
		}
		if actual.Path != wanted.Path {
			differences = append(differences, fmt.Sprintf("operation %s: path %s, want %s", id, actual.Path, wanted.Path))
		}
		differences = append(differences, compareSets("operation "+id+" query", wanted.Query, actual.Query)...)
	}
	differences = append(differences, compareSets("reason code", want.ReasonCodes, got.ReasonCodes)...)
	differences = append(differences, compareSets("case", want.Passed, got.Passed)...)
	differences = append(differences, compareSets("scenario", want.Scenarios, got.Scenarios)...)
	for id, reason := range got.Skipped {
		differences = append(differences, fmt.Sprintf("skipped: %s (%s)", id, reason))
	}
	slices.Sort(differences)
	return differences
}

func compareSets(kind string, want, got []string) []string {
	var differences []string
	for _, id := range want {
		if !slices.Contains(got, id) {
			differences = append(differences, fmt.Sprintf("%s missing: %s", kind, id))
		}
	}
	seen := map[string]bool{}
	for _, id := range got {
		if seen[id] {
			differences = append(differences, fmt.Sprintf("%s reported twice: %s", kind, id))
			continue
		}
		seen[id] = true
		if !slices.Contains(want, id) {
			differences = append(differences, fmt.Sprintf("%s not in the contract: %s", kind, id))
		}
	}
	return differences
}
