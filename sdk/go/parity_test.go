package godwit

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
)

type parity struct {
	mu      sync.Mutex
	passed  map[string][]string
	skipped map[string]string
}

var recorder = &parity{passed: map[string][]string{}, skipped: map[string]string{}}

func TestMain(m *testing.M) {
	code := m.Run()
	if path := os.Getenv("GODWIT_SDK_REPORT"); path != "" {
		if err := recorder.write(path); err != nil {
			fmt.Fprintln(os.Stderr, "write the parity report:", err)
			code = 1
		}
	}
	os.Exit(code)
}

func (p *parity) track(t *testing.T, kind, id string) {
	t.Cleanup(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		switch {
		case t.Skipped():
			p.skipped[id] = "skipped by the test"
		case !t.Failed():
			p.passed[kind] = append(p.passed[kind], id)
		}
	})
}

func (p *parity) write(path string) error {
	type operation struct {
		Method string   `json:"method"`
		Path   string   `json:"path"`
		Query  []string `json:"query"`
	}
	operations := map[string]operation{}
	for name, route := range routes {
		operations[name] = operation{route.method, route.path, queryNames(route.query)}
	}
	for _, ids := range p.passed {
		slices.Sort(ids)
	}
	report, err := json.MarshalIndent(map[string]any{
		"language":     "go",
		"operations":   operations,
		"reason_codes": AdminReasonCodes,
		"passed":       append([]string{}, p.passed["case"]...),
		"scenarios":    append([]string{}, p.passed["scenario"]...),
		"skipped":      p.skipped,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(report, '\n'), 0o600)
}

func queryNames(filter any) []string {
	names := []string{}
	if filter != nil {
		for _, field := range reflect.VisibleFields(reflect.TypeOf(filter)) {
			name, _ := jsonName(field)
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
