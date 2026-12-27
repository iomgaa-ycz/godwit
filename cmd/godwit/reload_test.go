package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	key0      = "sk-test-a0"
	key0b     = "sk-test-a0-new"
	keyB2     = "sk-test-b-new"
	keyC      = "sk-test-c"
	callerNew = "sk-test-caller-new"
)

func (r *running) records(level, prefix string) []gjson.Result {
	var out []gjson.Result
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if line == "" {
			continue
		}
		if rec := gjson.Parse(line); rec.Get("level").Str == level && strings.HasPrefix(rec.Get("msg").Str, prefix) {
			out = append(out, rec)
		}
	}
	return out
}

func (r *running) reloads() int { return len(r.records("INFO", "configuration reloaded")) }

func (r *running) changes() []string {
	var out []string
	for _, rec := range r.records("INFO", "configuration reloaded") {
		out = append(out, rec.Get("change").Str)
	}
	return out
}

func eventually(t *testing.T, r *running, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("within 3 seconds, no: %s\nlog: %s", what, r.logs)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func atomicWrite(t *testing.T, path, content string) {
	t.Helper()
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	write(t, tmp, content)
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

type reloadWorld struct {
	d     deployment
	r     *running
	addr  string
	upURL string
	auths <-chan string
}

func startWorld(t *testing.T, limited func(auth string) bool, keys map[string]string) *reloadWorld {
	t.Helper()
	u, auths := limitingUpstream(t, nil, limited)
	accts := map[string]string{}
	for id, key := range keys {
		accts[id] = accountFileKey(u.URL, key)
	}
	d := deploy(t, "127.0.0.1:0", allPlugins, accts)
	r := start(t, d.config)
	return &reloadWorld{d: d, r: r, addr: r.started(t), upURL: u.URL, auths: auths}
}

func (w *reloadWorld) account(id string) string { return filepath.Join(w.d.accounts, id+".json") }

func (w *reloadWorld) put(t *testing.T, id, key string) {
	t.Helper()
	atomicWrite(t, w.account(id), accountFileKey(w.upURL, key))
}

func (w *reloadWorld) call(t *testing.T) (status int, credentials []string) {
	t.Helper()
	return callVia(t, w.addr, w.auths)
}

func callVia(t *testing.T, addr string, auths <-chan string) (status int, credentials []string) {
	t.Helper()
	status, _, err := postChat(addr)
	if err != nil {
		t.Fatalf("Chat call: %v", err)
	}
	for {
		select {
		case a := <-auths:
			credentials = append(credentials, strings.TrimPrefix(a, "Bearer "))
		default:
			return status, credentials
		}
	}
}

func (w *reloadWorld) expect(t *testing.T, what string, wantStatus int, wantKeys ...string) {
	t.Helper()
	if status, keys := w.call(t); status != wantStatus || !slices.Equal(keys, wantKeys) {
		t.Fatalf("%s: the call got status %d and sent the keys %q, want %d and %q\nlog: %s", what, status, keys, wantStatus, wantKeys, w.r.logs)
	}
}

func (w *reloadWorld) answeredBy(t *testing.T, key string) func() bool {
	return func() bool { _, keys := w.call(t); return slices.Equal(keys, []string{key}) }
}

func TestReloadConfigFileDebounceAndHash(t *testing.T) {
	w := startWorld(t, nil, map[string]string{"a1": upstreamKey})
	if n := w.r.reloads(); n != 0 {
		t.Fatalf("a start that changed nothing reloaded %d times, want 0", n)
	}
	orig := readFile(t, w.d.config)

	var last string
	for i, gap := range []time.Duration{0, 100 * time.Millisecond} {
		write(t, w.d.config, fmt.Sprintf("%sforward_all_headers: true\n# first %d\n", orig, i))
		time.Sleep(gap)
		last = fmt.Sprintf("%sforward_all_headers: true\n# second %d\n", orig, i)
		write(t, w.d.config, last)
		eventually(t, w.r, "one load", func() bool { return w.r.reloads() == i+1 })
		time.Sleep(300 * time.Millisecond)
		if n := w.r.reloads(); n != i+1 {
			t.Errorf("two writes %v apart made %d loads in all, want %d", gap, n, i+1)
		}
	}

	write(t, w.d.config, last)
	eventually(t, w.r, "the same bytes skipped as unchanged", func() bool {
		return len(w.r.records("DEBUG", "configuration file unchanged")) == 1
	})
	write(t, w.d.config, "")
	eventually(t, w.r, "an empty file skipped", func() bool {
		return len(w.r.records("INFO", "ignoring an empty configuration file")) == 1
	})
	if n := w.r.reloads(); n != 2 {
		t.Errorf("%d loads in all, want 2", n)
	}
}

func TestReloadRefusesABadConfig(t *testing.T) {
	w := startWorld(t, nil, map[string]string{"a1": upstreamKey})
	orig := readFile(t, w.d.config)
	tests := []struct{ name, config, want string }{
		{"YAML syntax error", "plugins: [\n", "decode"},
		{"misspelled plugin ID", strings.Replace(orig, "  - id: chat\n", "  - id: chatt\n", 1), `"chatt"`},
		{"listen changed", strings.Replace(orig, "127.0.0.1:0", "127.0.0.1:1", 1), "restart"},
		{"data_dir changed", strings.Replace(orig, w.d.dir, t.TempDir(), 1), "restart"},
	}

	for i, tt := range tests {
		atomicWrite(t, w.d.config, tt.config)
		refused := func() []gjson.Result { return w.r.records("ERROR", "configuration file refused") }
		eventually(t, w.r, tt.name+" refused", func() bool { return len(refused()) == i+1 })
		if tt.name == "YAML syntax error" {
			if rec := refused()[i]; rec.Get("reason").Str != "YAML syntax error" || rec.Get("err").Exists() {
				t.Errorf("%s: the record is %s, want reason %q and no err", tt.name, rec.Raw, "YAML syntax error")
			}
		} else if got := refused()[i].Get("err").Str; !strings.Contains(got, tt.want) {
			t.Errorf("%s: the error %q lacks %q", tt.name, got, tt.want)
		}
		w.expect(t, tt.name+": the old configuration is in force", http.StatusOK, upstreamKey)
	}

	atomicWrite(t, w.d.config, strings.Replace(orig, callerKey, callerNew, 1))
	eventually(t, w.r, "the right configuration loaded", func() bool { return w.r.reloads() == 1 })
	if status, _, err := postChatAs(w.addr, callerKey); err != nil || status != http.StatusUnauthorized {
		t.Errorf("the old caller key got %d, %v; want 401", status, err)
	}
	if status, _, err := postChatAs(w.addr, callerNew); err != nil || status != http.StatusOK {
		t.Errorf("the new caller key got %d, %v; want 200", status, err)
	}
}

func TestReloadAccountFiles(t *testing.T) {
	w := startWorld(t, func(auth string) bool { return auth == "Bearer "+keyA || auth == "Bearer "+key0b },
		map[string]string{"a": keyA, "b": keyB})
	w.expect(t, "a, the first by name, is asked and limited, so the call goes on to b", http.StatusOK, keyA, keyB)
	w.expect(t, "a is cooled, so b answers", http.StatusOK, keyB)

	atomicWrite(t, w.account("a"), strings.Replace(accountFileKey(w.upURL, keyA), `["test-model"]`, `["test-model","m2"]`, 1))
	eventually(t, w.r, "a updated", func() bool { return w.r.reloads() == 1 })
	w.expect(t, "a, updated, is still cooled", http.StatusOK, keyB)

	if err := os.Rename(w.account("a"), w.account("a")+"~"); err != nil {
		t.Fatal(err)
	}
	write(t, w.account("a"), strings.Replace(accountFileKey(w.upURL, keyA), `["test-model"]`, `["test-model","m3"]`, 1))
	eventually(t, w.r, "a saved over its backup", func() bool { return w.r.reloads() == 2 })
	w.expect(t, "a, saved over its backup, is still cooled", http.StatusOK, keyB)

	w.put(t, "0", key0)
	eventually(t, w.r, "0 put", func() bool { return w.r.reloads() == 3 })
	w.expect(t, "the new account answers first", http.StatusOK, key0)

	remove0 := func() {
		if err := os.Remove(w.account("0")); err != nil {
			t.Fatal(err)
		}
		eventually(t, w.r, "0 no longer a candidate", w.answeredBy(t, keyB))
	}
	remove0()
	w.put(t, "0", key0)
	eventually(t, w.r, "0 put again", func() bool { return w.r.reloads() == 5 })
	w.expect(t, "0 answers again", http.StatusOK, key0)
	remove0()

	write(t, filepath.Join(w.d.accounts, ".x.json"), accountFileKey(w.upURL, keyC))
	write(t, filepath.Join(w.d.accounts, "README.md"), "notes")
	if err := os.Mkdir(filepath.Join(w.d.accounts, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(w.d.accounts, "sub", "y.json"), accountFileKey(w.upURL, keyC))
	w.put(t, "0", key0b)
	w.put(t, "b", keyB2)
	eventually(t, w.r, "both files loaded", func() bool { return w.r.reloads() >= 8 })
	w.expect(t, "0 with its new key is limited, so the call goes on to b", http.StatusOK, key0b, keyB2)
	w.expect(t, "b with its new key", http.StatusOK, keyB2)
	if got, want := w.r.changes(), []string{
		"put account a", "put account a", "put account 0", "remove account 0", "put account 0", "remove account 0",
		"put account 0", "put account b",
	}; !slices.Equal(got, want) {
		t.Errorf("the changes were %q, want %q", got, want)
	}

	if err := os.RemoveAll(w.d.accounts); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.d.accounts, 0o750); err != nil {
		t.Fatal(err)
	}
	w.put(t, "c", keyC)
	eventually(t, w.r, "the account of the new directory", w.answeredBy(t, keyC))
	w.put(t, "c", keyC+"-2")
	eventually(t, w.r, "a change in the new directory", w.answeredBy(t, keyC+"-2"))
	eventually(t, w.r, "the lost watch logged", func() bool { return len(w.r.records("ERROR", "a watched directory was removed")) > 0 })
}

func TestReloadRemovesTheLastAccountAndResumes(t *testing.T) {
	w := startWorld(t, nil, map[string]string{"a1": upstreamKey})
	if err := os.Remove(w.account("a1")); err != nil {
		t.Fatal(err)
	}
	eventually(t, w.r, "the removal applied", func() bool { return w.r.reloads() == 1 })
	w.expect(t, "the pool is empty", http.StatusNotFound)
	warns := w.r.records("WARN", "no accounts loaded")
	if len(warns) != 1 || warns[0].Get("dir").Str != w.d.accounts {
		t.Fatalf("missing empty-table warning: %s", w.r.logs)
	}
	if len(w.r.records("ERROR", "removal of an account refused")) != 0 {
		t.Fatal("last account removal was refused")
	}
	w.put(t, "a1", keyC)
	eventually(t, w.r, "the new account applied", func() bool { return w.r.reloads() == 2 })
	w.expect(t, "the new account serves calls", http.StatusOK, keyC)
}

func TestReloadKeepsTheOldVersionOfABadFile(t *testing.T) {
	w := startWorld(t, func(auth string) bool { return auth == "Bearer "+keyA }, map[string]string{"a": keyA, "b": keyB})
	refused := func() int { return len(w.r.records("ERROR", "account file refused")) }
	atomicWrite(t, w.account("a"), "{")
	eventually(t, w.r, "a refused", func() bool { return refused() == 1 })
	w.expect(t, "a still has its old key, which is limited, so the call goes on to b", http.StatusOK, keyA, keyB)
	atomicWrite(t, w.account("a"), "{")
	eventually(t, w.r, "a refused again", func() bool { return refused() == 2 })

	w.put(t, "b", keyB2)
	eventually(t, w.r, "b put", func() bool { return w.r.reloads() == 1 })
	w.expect(t, "b has its new key", http.StatusOK, keyB2)
	write(t, w.d.config, strings.Replace(readFile(t, w.d.config), callerKey, callerNew, 1))
	eventually(t, w.r, "the configuration changed", func() bool { return w.r.reloads() == 2 })
	if status, _, err := postChatAs(w.addr, callerNew); err != nil || status != http.StatusOK {
		t.Errorf("the new caller key got %d, %v; want 200", status, err)
	}
	for _, key := range []string{keyA, keyB, keyB2, callerKey, callerNew} {
		if n := strings.Count(w.r.logs.String(), key); n != 0 {
			t.Errorf("a key is in the log %d times, want 0", n)
		}
	}
}

func TestReloadRetriesWhatWasRefused(t *testing.T) {
	w := startWorld(t, nil, map[string]string{"a1": upstreamKey})
	orig := readFile(t, w.d.config)
	refused := func(prefix string) int { return len(w.r.records("ERROR", prefix)) }

	typesafe := `{"adapter":"typesafe","models":["m"],"credential":"` + keyC + `","settings":{"base_url":"http://upstream.test"}}`
	atomicWrite(t, w.account("t"), typesafe)
	eventually(t, w.r, "the account refused", func() bool { return refused("account file refused") == 1 })

	atomicWrite(t, w.account("t"), typesafe)
	eventually(t, w.r, "the account refused again", func() bool { return refused("account file refused") == 2 })
	write(t, w.d.config, orig+"  - id: typesafe\n")
	eventually(t, w.r, "the account put after the configuration", func() bool { return w.r.reloads() == 2 })

	write(t, w.d.config, orig)
	eventually(t, w.r, "the configuration refused", func() bool { return refused("configuration file refused") == 1 })
	if err := os.Remove(w.account("t")); err != nil {
		t.Fatal(err)
	}
	eventually(t, w.r, "the configuration made after the account's removal", func() bool { return w.r.reloads() == 4 })
	if got, want := w.r.changes(), []string{"configuration", "put account t", "remove account t", "configuration"}; !slices.Equal(got, want) {
		t.Errorf("the changes were %q, want %q", got, want)
	}
	if n := refused("account file refused") + refused("configuration file refused"); n != 3 {
		t.Errorf("%d error records, want the 3 refusals of the files and no more (a retry that is refused is a warning)", n)
	}
}

var gate struct {
	sync.Mutex
	loadHold, applyHold chan struct{}
	loading, applying   chan struct{}
	instances           int
	saves               []int
	events              []string
}

func init() {
	contract.Register(contract.Manifest{ID: "gated", Slots: []string{"store"}, Apply: func(ctx contract.Ctx) error {
		gate.Lock()
		gate.instances++
		n, hold, entered := gate.instances, gate.applyHold, gate.applying
		gate.Unlock()
		if hold != nil {
			entered <- struct{}{}
			<-hold
		}
		undo, err := ctx.Registry().Store(gatedStore{n: n})
		if err != nil {
			return fmt.Errorf("gated: %w", err)
		}
		ctx.OnDispose(undo)
		ctx.OnDispose(func() {
			gate.Lock()
			defer gate.Unlock()
			gate.events = append(gate.events, "dispose")
		})
		return nil
	}})
}

type gatedStore struct{ n int }

func (gatedStore) Load(context.Context) (contract.State, error) {
	gate.Lock()
	hold, entered := gate.loadHold, gate.loading
	gate.Unlock()
	if hold != nil {
		entered <- struct{}{}
		<-hold
	}
	return contract.State{}, nil
}

func (s gatedStore) Save(context.Context, contract.State) error {
	gate.Lock()
	defer gate.Unlock()
	gate.saves = append(gate.saves, s.n)
	gate.events = append(gate.events, "save")
	return nil
}

func resetGate(t *testing.T) {
	t.Helper()
	reset := func() {
		gate.Lock()
		defer gate.Unlock()
		gate.loadHold, gate.applyHold, gate.loading, gate.applying, gate.instances, gate.saves, gate.events = nil, nil, nil, nil, 0, nil, nil
	}
	reset()
	t.Cleanup(reset)
}

func TestReloadCatchesUpAfterTheStart(t *testing.T) {
	resetGate(t)
	hold, loading := make(chan struct{}), make(chan struct{}, 1)
	gate.loadHold, gate.loading = hold, loading
	keyA2 := keyA + "-new"
	u, auths := limitingUpstream(t, nil, func(auth string) bool { return auth == "Bearer "+keyA2 })
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: gated\n", map[string]string{
		"a": accountFileKey(u.URL, keyA), "b": accountFileKey(u.URL, keyB),
	}, stateNone)
	r := start(t, d.config)
	select {
	case <-loading:
	case <-time.After(5 * time.Second):
		t.Fatalf("run did not reach the store plugin\nlog: %s", r.logs)
	}
	atomicWrite(t, filepath.Join(d.accounts, "a.json"), accountFileKey(u.URL, keyA2))
	if err := os.Remove(filepath.Join(d.accounts, "b.json")); err != nil {
		t.Fatal(err)
	}
	atomicWrite(t, filepath.Join(d.accounts, "c.json"), accountFileKey(u.URL, keyC))
	close(hold)
	addr := r.started(t)

	eventually(t, r, "the three changes made", func() bool { return r.reloads() == 3 })

	for _, want := range [][]string{{keyA2, keyC}, {keyC}} {
		if status, keys := callVia(t, addr, auths); status != http.StatusOK || !slices.Equal(keys, want) {
			t.Fatalf("the call got status %d and sent %q, want 200 and %q\nlog: %s", status, keys, want, r.logs)
		}
	}

	if err := r.stop(t, 3*time.Second); err != nil {
		t.Errorf("run returned %v after a stop, want nil", err)
	}
}

func TestStopDoesNotWaitForAStuckReload(t *testing.T) {
	s := startStreaming(t, "30s")
	hold, applying := make(chan struct{}), make(chan struct{}, 1)
	letGo := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(letGo)
	gate.Lock()
	gate.applyHold, gate.applying = hold, applying
	gate.Unlock()
	write(t, s.d.config, strings.Replace(readFile(t, s.d.config), "  - id: gated\n", "  - id: gated\n    config:\n      n: 2\n", 1))
	select {
	case <-applying:
	case <-time.After(5 * time.Second):
		t.Fatalf("no Reload reached the new instance\nlog: %s", s.r.logs)
	}

	s.r.cancel()
	eventually(t, s.r, "the server shut down while the Reload is stuck", func() bool { return !dials(s.addr) })
	select {
	case err := <-s.r.done:
		t.Fatalf("run returned (%v) with a stream in flight", err)
	case <-time.After(200 * time.Millisecond):
	}
	s.release()
	s.requireWholeAnswer(t)
	if err := s.r.wait(t, 5*time.Second); err != nil {
		t.Errorf("run returned %v after the stop, want nil", err)
	}
	if n := len(s.r.records("WARN", "the hot reload was still running")); n != 1 {
		t.Errorf("%d warnings that the hot reload was still running, want 1\nlog: %s", n, s.r.logs)
	}
	if events := gateEvents(); !slices.Contains(events, "save") || slices.Contains(events, "dispose") {
		t.Errorf("the store saw %q, want the last save and no clean-up of the plugins", events)
	}
	warned := s.r.records("WARN", "the plugin runtime is not stopped")
	if len(warned) != 1 || warned[0].Get("hot_reload_running").Raw != "true" || warned[0].Get("requests_in_flight").Raw != "false" {
		t.Errorf("want one warning that the runtime is not stopped because of the Reload, got %v", warned)
	}

	letGo()
	eventually(t, s.r, "the Reload, let go, ends by itself", func() bool { return s.r.reloads() == 1 })
	atomicWrite(t, filepath.Join(s.d.accounts, "late.json"), accountFile(s.upURL))
	time.Sleep(300 * time.Millisecond)
	if s.r.reloads() != 1 {
		t.Errorf("a file written after the stop was loaded")
	}
}

func TestNoReloadComesAfterTheStop(t *testing.T) {
	w := startWorld(t, nil, map[string]string{"a": keyA, "b": keyB})
	if err := os.Remove(w.account("b")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if err := w.r.stop(t, 3*time.Second); err != nil {
		t.Fatalf("run returned %v after the stop, want nil", err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := w.r.reloads(); n != 0 {
		t.Errorf("%d reloads after the stop, want 0\nlog: %s", n, w.r.logs)
	}
	if n := len(w.r.records("ERROR", "removal of an account refused")); n != 0 {
		t.Errorf("%d Reloads were called after the stop and refused\nlog: %s", n, w.r.logs)
	}
}
