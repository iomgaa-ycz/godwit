package admin

import (
	"context"
	"fmt"
	"maps"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

const cancelAccounts = 40

var cancelSources = map[string][]string{
	"/admin/v1/status":  {"calls", "view", "processStart", "scan", "snapshot", "projection", "reloads"},
	"/admin/v1/config":  {"view", "manifests", "flags", "authPlugins", "events", "detailLimit", "models", "policies", "projects", "service", "keys", "storedService"},
	"/admin/v1/plugins": {"view", "members", "manifests"},
}

type tap struct {
	stage  string
	cancel context.CancelFunc
	n      map[string]int
}

func (t *tap) hit(source string) {
	t.n[source]++
	if t.stage == source {
		t.cancel()
	}
}

type tapView struct {
	*fakeView
	t *tap
}

func (v tapView) ModelsWithoutCallable(now time.Time) []string {
	defer v.t.hit("scan")
	return v.fakeView.ModelsWithoutCallable(now)
}

func (v tapView) Members() []string {
	defer v.t.hit("members")
	return v.fakeView.Members()
}

func (v tapView) Flags() engine.AdminFlags {
	defer v.t.hit("flags")
	return v.fakeView.Flags()
}

func (v tapView) AuthPlugins() []string {
	defer v.t.hit("authPlugins")
	return v.fakeView.AuthPlugins()
}

func (v tapView) DetailLimit() int {
	defer v.t.hit("detailLimit")
	return v.fakeView.DetailLimit()
}

func (v tapView) Models() []engine.AdminModel {
	defer v.t.hit("models")
	return v.fakeView.Models()
}

func (v tapView) Service(name string) (string, any, bool) {
	source := "service"
	if name == authapi.StoredKeysService {
		source = "storedService"
	}
	defer v.t.hit(source)
	return v.fakeView.Service(name)
}

func (v tapView) Policies() []engine.AdminPolicy {
	defer v.t.hit("policies")
	return v.fakeView.Policies()
}

func (v tapView) Projects() []engine.AdminProject {
	defer v.t.hit("projects")
	return v.fakeView.Projects()
}

type tapCalls struct {
	*fakeCalls
	t *tap
}

func (c tapCalls) AdminCalls(ctx context.Context, now time.Time) ([]ledgerapi.AdminCall, error) {
	defer c.t.hit("calls")
	out, err := c.fakeCalls.AdminCalls(ctx, now)
	if c.t.stage == "calls failed" {
		c.t.cancel()
		return nil, context.Canceled
	}
	return out, err
}

func (c tapCalls) ProcessStart() time.Time {
	defer c.t.hit("processStart")
	return c.fakeCalls.ProcessStart()
}

type tapBackend struct {
	*backend
	t *tap
}

func (b tapBackend) AdminAccounts(time.Time) []engine.AdminAccount {
	defer b.t.hit("snapshot")
	out := make([]engine.AdminAccount, cancelAccounts)
	for i := range out {
		out[i] = b.account(fmt.Sprintf("acct-%d", i))
	}
	return out
}

type tapReloads struct{ t *tap }

func (r tapReloads) LastReload() (watcher.LastReload, bool) {
	defer r.t.hit("reloads")
	return watcher.LastReload{}, false
}

type tapKeys struct{ t *tap }

func (k tapKeys) ListKeys(context.Context) ([]authapi.KeyInfo, error) {
	defer k.t.hit("keys")
	return nil, nil
}

type tapManifests struct {
	t     *tap
	inner fakeManifests
}

func (m tapManifests) Manifests() []pluginrt.ManifestInfo {
	defer m.t.hit("manifests")
	return m.inner.Manifests()
}

type countingContext struct {
	context.Context
	checks, flipAt *int
}

func (c countingContext) Err() error {
	*c.checks++
	if *c.flipAt > 0 && *c.checks >= *c.flipAt {
		return context.Canceled
	}
	return c.Context.Err() //nolint:wrapcheck
}

type countingWriter struct {
	*httptest.ResponseRecorder
	headers, writes int
}

func (w *countingWriter) WriteHeader(code int) {
	w.headers++
	w.ResponseRecorder.WriteHeader(code)
}

func (w *countingWriter) Write(b []byte) (int, error) {
	w.writes++
	return w.ResponseRecorder.Write(b) //nolint:wrapcheck
}

type outcome struct {
	n        map[string]int
	checks   int
	released int
	headers  int
	writes   int
	code     int
}

func readWithCancel(t *testing.T, stage, path string, flipAt int) outcome {
	t.Helper()
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	w := standardGateway()
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	ctx := countingContext{base, &checks, &flipAt}
	tp := &tap{stage: stage, cancel: cancel, n: map[string]int{}}
	w.view.service = tapKeys{tp}
	cfg := w.config()
	cfg.Calls = tapCalls{w.calls, tp}
	cfg.Plugins = tapManifests{tp, w.manifests}
	cfg.Reloads = tapReloads{tp}
	cfg.Events = func() ledgerapi.EventConfig {
		defer tp.hit("events")
		return w.events
	}
	cfg.Gateway = func() GatewayView {
		defer tp.hit("view")
		return tapView{w.view, tp}
	}
	cfg.projectAccounts = func(accounts []engine.AdminAccount, now time.Time) []accountStatus {
		defer tp.hit("projection")
		tp.n["projected"] += len(accounts)
		return h.accountViews(accounts, now)
	}
	cfg.apply(h)
	h.backend = tapBackend{b, tp}
	if stage == "start" {
		cancel()
	}
	r := httptest.NewRequestWithContext(ctx, "GET", path, nil)
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
	r.Header.Set("Authorization", "Bearer "+key)
	rec := &countingWriter{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(rec, r)
	return outcome{tp.n, checks, w.view.released, rec.headers, rec.writes, rec.Code}
}

func expectedReads(sources []string, upTo string) map[string]int {
	want := map[string]int{}
	for _, s := range sources {
		want[s] = 1
		if s == "projection" {
			want["projected"] = cancelAccounts
		}
		if s == upTo {
			break
		}
	}
	return want
}

func TestReadRoutesNeverStartASourceReadOnceTheRequestIsCancelled(t *testing.T) {
	for path, sources := range cancelSources {
		stages := append([]string{"start"}, sources...)
		if path == "/admin/v1/status" {
			stages = append(stages, "calls failed")
		}
		cases := map[string]map[string]int{"": expectedReads(sources, "")}
		for _, stage := range stages {
			cases[stage] = map[string]int{}
			if stage != "start" {
				upTo := stage
				if stage == "calls failed" {
					upTo = "calls"
				}
				cases[stage] = expectedReads(sources, upTo)
			}
		}
		total := readWithCancel(t, "", path, 0).checks
		cases["during encoding"] = expectedReads(sources, "")
		for stage, want := range cases {
			t.Run(path+" cancelled at "+stage, func(t *testing.T) {
				flip := 0
				if stage == "during encoding" {
					flip = total
				}
				got := readWithCancel(t, stage, path, flip)
				if !maps.Equal(got.n, want) {
					t.Fatalf("source reads %v, want %v", got.n, want)
				}
				written := got.headers+got.writes != 0
				if written != (stage == "") || got.code != 200 {
					t.Fatalf("headers %d, writes %d, status %d", got.headers, got.writes, got.code)
				}
				if released := got.n["view"]; got.released != released {
					t.Fatalf("view taken %d times and released %d times", released, got.released)
				}
			})
		}
	}
}

type cancellingValue struct{ cancel context.CancelFunc }

func (v cancellingValue) MarshalJSON() ([]byte, error) {
	v.cancel()
	return []byte(`{"cancelled":false}`), nil
}

func TestSuccessIsNotWrittenWhenTheRequestIsCancelledWhileEncoding(t *testing.T) {
	for name, cancelled := range map[string]bool{"live": false, "cancelled while encoding": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			rec := &countingWriter{ResponseRecorder: httptest.NewRecorder()}
			value := cancellingValue{func() {}}
			if cancelled {
				value = cancellingValue{cancel}
			}
			writeJSONUnlessCancelled(ctx, rec, 200, value)
			if written := rec.headers+rec.writes != 0; written == cancelled {
				t.Fatalf("headers %d, writes %d", rec.headers, rec.writes)
			}
		})
	}
}

func TestEncodingFailureWritesNothingForACancelledRequest(t *testing.T) {
	for name, cancelled := range map[string]bool{"live": false, "cancelled": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cancelled {
				cancel()
			}
			rec := &countingWriter{ResponseRecorder: httptest.NewRecorder()}
			writeJSONUnlessCancelled(ctx, rec, 200, map[string]any{"x": make(chan int)})
			if want := 500; cancelled && rec.headers != 0 || !cancelled && rec.Code != want {
				t.Fatalf("headers %d, status %d", rec.headers, rec.Code)
			}
		})
	}
}
