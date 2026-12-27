package main

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCancelDuringTheInitialReloadStillShutsDown(t *testing.T) {
	resetGate(t)
	loadHold, loading := make(chan struct{}), make(chan struct{}, 1)
	applyHold, applying := make(chan struct{}), make(chan struct{}, 1)
	releaseLoad := sync.OnceFunc(func() { close(loadHold) })
	releaseApply := sync.OnceFunc(func() { close(applyHold) })
	t.Cleanup(releaseLoad)
	t.Cleanup(releaseApply)
	gate.Lock()
	gate.loadHold, gate.loading = loadHold, loading
	gate.Unlock()
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: gated\n", nil, stateNone)
	r := start(t, d.config)
	select {
	case <-loading:
	case <-time.After(5 * time.Second):
		t.Fatalf("the run did not reach the store plugin\nlog: %s", r.logs)
	}
	gate.Lock()
	gate.applyHold, gate.applying = applyHold, applying
	gate.Unlock()
	write(t, filepath.Join(d.dir, "config.yaml"), strings.Replace(readFile(t, d.config), "  - id: gated\n", "  - id: gated\n    config:\n      n: 2\n", 1))
	releaseLoad()
	select {
	case <-applying:
	case <-time.After(5 * time.Second):
		t.Fatalf("the initial scan did not reach the stuck Reload\nlog: %s", r.logs)
	}

	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Errorf("run returned %v after the cancellation, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("run did not return while the initial Reload was stuck\nlog: %s", r.logs)
	}
	if n := len(r.records("WARN", "the hot reload was still running")); n != 1 {
		t.Errorf("%d warnings that the hot reload was still running, want 1\nlog: %s", n, r.logs)
	}
	warned := r.records("WARN", "the plugin runtime is not stopped")
	if len(warned) != 1 || warned[0].Get("hot_reload_running").Raw != "true" {
		t.Errorf("want one warning that the runtime is not stopped because of the Reload, got %v", warned)
	}
}
