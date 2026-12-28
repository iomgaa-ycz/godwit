package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

const (
	keyA = "sk-test-a"
	keyB = "sk-test-b"
)

func stateFile(d deployment) string { return filepath.Join(d.state, "state.json") }

func readState(t *testing.T, d deployment) []byte {
	t.Helper()
	b, err := os.ReadFile(stateFile(d))
	if err != nil {
		t.Fatalf("read the state file: %v", err)
	}
	return b
}

func readBack(t *testing.T, r *running) gjson.Result {
	t.Helper()
	line := r.logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "saved state read back" })
	if line == "" {
		t.Fatalf("no record that the saved state was read back\nlog: %s", r.logs)
	}
	return gjson.Parse(line)
}

func startRecord(r *running) string {
	return r.logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" })
}

func TestRunStateChoice(t *testing.T) {
	tests := []struct {
		name      string
		mode      stateMode
		wantErr   []string
		wantState string
		wantWarn  bool
	}{
		{"no store and no switch", stateNone, []string{"restore state", "allow_memory_only_state", "no store plugin"}, "", false},
		{"switch and no store", stateInMemory, nil, "memory only", true},
		{"store and no switch", stateInFile, nil, "file", false},
		{"store and switch", stateBoth, []string{"restore state", "allow_memory_only_state", `"file"`, "contradict"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, _ := upstream(t, nil)
			d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile(u.URL)}, tt.mode)
			r := start(t, d.config)
			if len(tt.wantErr) > 0 {
				err := r.wait(t, 5*time.Second)
				if err == nil {
					t.Fatal("run returned nil, want an error")
				}
				for _, w := range tt.wantErr {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("error %q lacks %q", err, w)
					}
				}
				if startRecord(r) != "" {
					t.Error("run logged that it started, then returned an error")
				}
				return
			}
			r.started(t)
			if got := gjson.Get(startRecord(r), "state").Str; got != tt.wantState {
				t.Errorf("state of the start-up record is %q, want %q", got, tt.wantState)
			}
			warned := r.logs.find(func(l string) bool {
				return gjson.Get(l, "level").Str == "WARN" && strings.Contains(gjson.Get(l, "msg").Str, "the state is kept in memory only")
			}) != ""
			if warned != tt.wantWarn {
				t.Errorf("warning about the memory-only state is %v, want %v\nlog: %s", warned, tt.wantWarn, r.logs)
			}
			if err := r.stop(t, 3*time.Second); err != nil {
				t.Errorf("run returned %v after a stop, want nil", err)
			}
		})
	}
}

func TestRunStateSurvivesARestart(t *testing.T) {
	u, auths := limitingUpstream(t, nil, func(auth string) bool { return auth == "Bearer "+keyA })
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{
		"a": accountFileKey(u.URL, keyA), "b": accountFileKey(u.URL, keyB),
	}, stateInFile)

	first := start(t, d.config)
	addr := first.started(t)
	if got := readBack(t, first).Get("placed").Int(); got != 0 {
		t.Errorf("the first start put back %d records, want 0", got)
	}
	sent := time.Now()
	if status, body, err := postChat(addr); err != nil || status != http.StatusOK {
		t.Fatalf("first call: %d %s, %v; want 200 (a is limited, and b answers)", status, body, err)
	}
	answered := time.Now()

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(stateFile(d))
		if err == nil && gjson.GetBytes(b, `cooldowns.#(account_id=="a")`).Exists() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("5 seconds after the 429 the running process has not saved the cooldown of a (read error %v)\nlog: %s", err, first.logs)
		}
	}
	if err := first.stop(t, 3*time.Second); err != nil {
		t.Fatalf("run returned %v after a stop, want nil", err)
	}

	state := readState(t, d)
	cooldowns := gjson.GetBytes(state, "cooldowns")
	if n := len(cooldowns.Array()); n != 1 {
		t.Fatalf("the state file has %d cooldowns, want 1: %s", n, state)
	}
	c := cooldowns.Get("0")
	if c.Get("account_id").Str != "a" || c.Get("model").Str != "" || !c.Get("rate_limit").Bool() {
		t.Errorf("cooldown %s, want the account-level rate limit of a", c.Raw)
	}
	until, err := time.Parse(time.RFC3339Nano, c.Get("until").Str)
	if err != nil {
		t.Fatalf("until of the cooldown: %v", err)
	}
	const retryAfter = 600 * time.Second
	if until.Before(sent.Add(retryAfter)) || until.After(answered.Add(retryAfter)) {
		t.Errorf("the cooldown ends at %v, want between %v and %v", until, sent.Add(retryAfter), answered.Add(retryAfter))
	}

	if n := len(gjson.GetBytes(state, "affinities").Array()); n != 1 || gjson.GetBytes(state, "affinities.0.account_id").Str != "b" {
		t.Errorf("the state file has the session records %s, want one, on b", gjson.GetBytes(state, "affinities").Raw)
	}

	second := start(t, d.config)
	addr = second.started(t)
	if got := readBack(t, second).Get("placed").Int(); got != 2 {
		t.Errorf("the second start put back %d records, want 2: the cooldown and the session", got)
	}
	if got := gjson.Get(startRecord(second), "state").Str; got != "file" {
		t.Errorf("state of the second start-up record is %q, want file", got)
	}
	if status, body, err := postChat(addr); err != nil || status != http.StatusOK {
		t.Fatalf("second call: %d %s, %v; want 200 (b answers)", status, body, err)
	}
	if err := second.stop(t, 3*time.Second); err != nil {
		t.Fatalf("run returned %v after a stop, want nil", err)
	}
	var got []string
	for len(auths) > 0 {
		got = append(got, <-auths)
	}
	if want := []string{"Bearer " + keyA, "Bearer " + keyB, "Bearer " + keyB}; !slices.Equal(got, want) {
		t.Errorf("the upstream got the credentials %q, want %q: a and then b by the first process, b by the second", got, want)
	}
}

func TestRunLastSaveFollowsTheRequestsInFlight(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	u, arrived := limitingUpstream(t, release, func(string) bool { return true })
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFileKey(u.URL, keyA)}, stateInFile)
	r := start(t, d.config)
	addr := r.started(t)

	type reply struct {
		status int
		err    error
	}
	replied := make(chan reply, 1)
	go func() {
		status, _, err := postChat(addr)
		replied <- reply{status, err}
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream got no request")
	}

	r.cancel()
	for deadline := time.Now().Add(2 * time.Second); dials(addr); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the server still accepts connections 2 seconds after the stop")
		}
	}
	unblock()

	if err := r.wait(t, 4*time.Second); err != nil {
		t.Fatalf("run returned %v after a stop, want nil", err)
	}
	select {
	case got := <-replied:
		if got.err != nil || got.status != http.StatusServiceUnavailable {
			t.Errorf("the call in flight got %d, %v; want 503 (the upstream limited the only account)", got.status, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call in flight never ended")
	}
	state := readState(t, d)
	if n := len(gjson.GetBytes(state, "cooldowns").Array()); n != 1 || gjson.GetBytes(state, "cooldowns.0.account_id").Str != "a" {
		t.Errorf("the state file after the stop is %s, want the cooldown of a, made by the call in flight", state)
	}
	if line := r.logs.find(func(l string) bool { return strings.Contains(gjson.Get(l, "msg").Str, "shutdown did not finish") }); line != "" {
		t.Errorf("the shutdown did not wait for the request: %s", line)
	}
}

func TestRunLastSaveFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a directory that has no write permission")
	}
	u, _ := upstream(t, nil)
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile(u.URL)}, stateInFile)
	r := startCLI(t, d.config)
	r.started(t)

	if err := os.Chmod(d.state, 0o500); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(d.state, 0o700); err != nil { //nolint:gosec
			t.Error(err)
		}
	})
	if err := r.stop(t, 5*time.Second); err == nil {
		t.Error("cli finished with status 0, want 1")
	}
	if r.code != exitFailure {
		t.Errorf("exit status %d, want %d", r.code, exitFailure)
	}
	var failed []string
	for _, l := range strings.Split(r.logs.String(), "\n") {
		if gjson.Get(l, "level").Str == "ERROR" {
			failed = append(failed, l)
		}
	}
	if len(failed) != 1 || gjson.Get(failed[0], "msg").Str != "godwit failed" {
		t.Fatalf("error-level records %q, want exactly one, godwit failed", failed)
	}
	for _, w := range []string{"the final save of the state failed", stateFile(d)} {
		if got := gjson.Get(failed[0], "err").Str; !strings.Contains(got, w) {
			t.Errorf("err of the record %q lacks %q", got, w)
		}
	}
}

func TestRunRefusesAnUnreadableState(t *testing.T) {
	addr := freeAddr(t)
	u, _ := upstream(t, nil)
	d := deployWith(t, addr, allPlugins, map[string]string{"a1": accountFile(u.URL)}, stateInFile)
	zeros := bytes.Repeat([]byte{0}, 64)
	write(t, stateFile(d), string(zeros))
	write(t, stateFile(d)+".bak", string(zeros))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	logs := &logBuf{}
	err := run(ctx, d.config, logs.logger(), io.Discard)
	if err == nil {
		t.Fatal("run returned nil, want an error")
	}
	for _, w := range []string{"restore state", stateFile(d)} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q lacks %q", err, w)
		}
	}
	if logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" }) != "" {
		t.Error("run logged that it started, then returned an error")
	}
	if dials(addr) {
		t.Errorf("%s is listened on after run refused to start", addr)
	}

	entries, err := os.ReadDir(d.state)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"state.json", "state.json.bak", "state.json.lock"}; !slices.Equal(names, want) {
		t.Errorf("the state directory has %q, want %q only", names, want)
	}
	for _, p := range []string{stateFile(d), stateFile(d) + ".bak"} {
		got, err := os.ReadFile(p) //nolint:gosec
		if err != nil || !bytes.Equal(got, zeros) {
			t.Errorf("%s is %v (error %v), want the 64 zero bytes it was", p, got, err)
		}
	}
}

func TestRunStoppedBeforeTheStateIsRead(t *testing.T) {
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile("http://upstream.test")}, stateInFile)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logs := &logBuf{}
	if err := run(ctx, d.config, logs.logger(), io.Discard); err != nil {
		t.Fatalf("run returned %v, want nil\nlog: %s", err, logs)
	}
	if got := gjson.GetBytes(readState(t, d), "version").Int(); got != 2 {
		t.Errorf("the state file has version %d, want 2: the last save did not run", got)
	}
}
