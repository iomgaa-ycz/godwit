package watcher

import (
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func TestAConflictWithTheStoredStateIsReportedAsInvalid(t *testing.T) {
	w := eventsWatcher(t)
	if err := w.engine.ChangeStoredProject("alpha", &engine.Project{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	keyInUse := false
	if err := w.engine.SetPluginCheck(func(*pluginrt.Set) error {
		if keyInUse {
			return &engine.ConflictError{Reason: "key in use", Names: []string{reasonSentinel}}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	scan := func(body string) SourceResult {
		t.Helper()
		putManagementFile(t, w.configPath, body)
		results := evScan(t, w)
		if len(results) != 1 {
			t.Fatalf("results %+v", results)
		}
		return results[0]
	}
	invalid := func(got SourceResult, reason string) {
		t.Helper()
		if got.Result != "invalid" || got.Reason == nil || *got.Reason != reason {
			t.Fatalf("result %+v, want invalid with %q", got, reason)
		}
		if !w.engine.ConfiguresProject("alpha") {
			return
		}
		t.Fatal("the refused file is in force")
	}
	invalid(scan(evBody(w, "", "projects:\n  alpha: {}\n", evAdapter)), engine.ReasonProjectConflict)
	invalid(scan(evBody(w, "", "projects:\n  beta: {}\n  alpha: {policy: standard}\n", evAdapter)), engine.ReasonProjectConflict)
	if w.engine.ConfiguresProject("beta") {
		t.Fatal("a part of the refused file is in force")
	}
	keyInUse = true
	invalid(scan(evBody(w, "", "projects:\n  beta: {}\n", evAdapter)), "key in use")
	keyInUse = false
	if got := scan(evBody(w, "", "projects:\n  beta: {}\n", evAdapter, "\n")); got.Result != "applied" || !w.engine.ConfiguresProject("beta") {
		t.Fatalf("a file without a conflict: %+v", got)
	}
}
