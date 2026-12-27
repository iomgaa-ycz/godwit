package reload_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
)

func entriesWithProjects(t *testing.T, dir string, projects []string) []pluginrt.Entry {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{"keys": []map[string]any{{"id": "lab", "key": callerKey, "projects": projects}}})
	if err != nil {
		t.Fatal(err)
	}
	es := entries(t, dir)
	for i := range es {
		if es[i].ID == statickeys.ID {
			es[i].Config = cfg
		}
	}
	return es
}

func TestReloadRefusesReservedProject(t *testing.T) {
	dir := t.TempDir()
	w := newWorld(t, dir)
	if got := w.call(); got != 200 {
		t.Fatalf("the first call returned %d", got)
	}
	before := w.gen()
	for _, projects := range [][]string{{"none"}, {"~"}, {"~x"}, {"allowed", "none"}} {
		err := w.eng.Reload(context.Background(), engine.ReplaceConfig(entriesWithProjects(t, dir, projects), w.opts))
		if err == nil || !strings.Contains(err.Error(), statickeys.ID) {
			t.Fatalf("reload with projects %v returned %v, want an error naming %s", projects, err, statickeys.ID)
		}
		if got := w.gen(); got != before {
			t.Fatalf("reload with projects %v moved the generation from %d to %d", projects, before, got)
		}
		if got := w.call(); got != 200 {
			t.Fatalf("the old key returned %d after the refused reload", got)
		}
	}

	if err := w.eng.Reload(context.Background(), engine.ReplaceConfig(entriesWithProjects(t, dir, []string{"None"}), w.opts)); err != nil {
		t.Fatalf("reload with projects [None]: %v", err)
	}
	if got := w.gen(); got <= before {
		t.Fatalf("the generation is %d after an accepted reload, want more than %d", got, before)
	}
	if got := w.call(); got != 200 {
		t.Fatalf("the key returned %d after the accepted reload", got)
	}
}
