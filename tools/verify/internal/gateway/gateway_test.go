package gateway

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const sentinel = "GODWIT_VERIFY_SENTINEL"

func script(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-godwit")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	run := filepath.Join(dir, "run")
	if err := os.Mkdir(run, 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, run
}

func ready(t *testing.T, run string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(run, "ready")); err == nil {
			return
		}
	}
	t.Fatal("the fake gateway never installed its signal trap")
}

func envOf(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		k, v, _ := strings.Cut(l, "=")
		out[k] = v
	}
	return out
}

func TestBothChildrenGetOnlyTheirExplicitEnvironment(t *testing.T) {
	t.Setenv(sentinel, "must-not-leak")
	t.Setenv("HTTPS_PROXY", "http://leak.invalid:1")
	bin, run := script(t, `/usr/bin/env > "$(/bin/pwd)/env-$1.txt"
[ "$1" = version ] && echo "godwit test-build"
exit 0
`)
	v, err := Version(bin, run)
	if err != nil || v != "godwit test-build" {
		t.Fatalf("version %q %v", v, err)
	}
	variants := []string{""}
	pin := exec.CommandContext(t.Context(), "/usr/bin/taskset", "-c", "0", "/bin/true")
	pin.Dir, pin.Env = run, []string{"PATH=/usr/bin:/bin", "HOME=" + run, "TZ=UTC"}
	if out, err := pin.CombinedOutput(); err == nil {
		variants = append(variants, "0")
	} else {
		t.Logf("the pinned variant is skipped: %v %s", err, out)
	}
	for _, cpus := range variants {
		_ = os.Remove(filepath.Join(run, "env-serve.txt"))
		p, err := Launch(bin, run, filepath.Join(run, "log-"+cpus), cpus, "http://127.0.0.1:9")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Reap)
		<-p.done
		serve := envOf(t, filepath.Join(run, "env-serve.txt"))
		if serve["HTTPS_PROXY"] != "http://127.0.0.1:9" || serve["HTTP_PROXY"] != "http://127.0.0.1:9" || serve["NO_PROXY"] != "127.0.0.1,localhost" {
			t.Fatalf("serve proxy environment %v", serve)
		}
		check(t, serve, run)
	}
	probe := envOf(t, filepath.Join(run, "env-version.txt"))
	check(t, probe, run)
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		if _, ok := probe[k]; ok {
			t.Fatalf("the version probe inherited %s", k)
		}
	}
}

func check(t *testing.T, env map[string]string, run string) {
	t.Helper()
	if _, leaked := env[sentinel]; leaked {
		t.Fatalf("%s leaked into the child: %v", sentinel, env)
	}
	if env["PATH"] != "/usr/bin:/bin" || env["HOME"] != run || env["TZ"] != "UTC" {
		t.Fatalf("child environment %v", env)
	}
	for k := range env {
		switch k {
		case "PATH", "HOME", "TZ", "PWD", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY":
		default:
			t.Fatalf("unexpected variable %s in the child environment", k)
		}
	}
	if env["PWD"] != "" && env["PWD"] != run {
		t.Fatalf("child ran in %s, want the run root %s", env["PWD"], run)
	}
}

func TestEarlyExitAndFailedReadinessAreReported(t *testing.T) {
	bin, run := script(t, "echo starting; echo broken config >&2; exit 3\n")
	p, err := Launch(bin, run, filepath.Join(run, "log"), "", "http://127.0.0.1:9")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Reap)
	err = p.WaitReady("127.0.0.1:9", 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "exited before it listened") || !strings.Contains(err.Error(), "broken config") {
		t.Fatalf("readiness error %v", err)
	}
	st, err := p.Stop(time.Second)
	if err == nil || st.Exit != 3 {
		t.Fatalf("stop after exit: %+v %v", st, err)
	}

	bin, run = script(t, "trap '' TERM\n: > ready\nwhile :; do sleep 0.05; done\n")
	p, err = Launch(bin, run, filepath.Join(run, "log"), "", "http://127.0.0.1:9")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Reap)
	ready(t, run)
	addr, err := FreePort()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.WaitReady(addr, 300*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not listen in time") {
		t.Fatalf("readiness error %v", err)
	}
	st, err = p.Stop(300 * time.Millisecond)
	if err != nil || !st.Killed || st.Exit != -1 || !p.Exited() {
		t.Fatalf("stop of a stuck child: %+v %v", st, err)
	}
}

func TestStopReportsTheExitOfADrainedChild(t *testing.T) {
	bin, run := script(t, "trap 'exit 0' TERM\n: > ready\nwhile :; do sleep 0.05; done\n")
	p, err := Launch(bin, run, filepath.Join(run, "log"), "", "http://127.0.0.1:9")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Reap)
	ready(t, run)
	st, err := p.Stop(5 * time.Second)
	if err != nil || st.Killed || st.Exit != 0 {
		t.Fatalf("stop: %+v %v", st, err)
	}
	bin, run = script(t, "trap 'exit 4' TERM\n: > ready\nwhile :; do sleep 0.05; done\n")
	p, err = Launch(bin, run, filepath.Join(run, "log"), "", "http://127.0.0.1:9")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Reap)
	ready(t, run)
	if st, err = p.Stop(5 * time.Second); err != nil || st.Exit != 4 {
		t.Fatalf("stop: %+v %v", st, err)
	}
}

func TestSanitizeKeepsOnlyMethodAndDestination(t *testing.T) {
	cases := []struct{ in, method, dest string }{
		{"CONNECT auth.openai.com:443 HTTP/1.1\r\n", "CONNECT", "auth.openai.com:443"},
		{"GET http://user:secret@api.example.com:8080/v1/x?key=secret HTTP/1.1\r\n", "GET", "http://api.example.com:8080"},
		{"POST /v1/chat?token=secret HTTP/1.1\r\n", "POST", "(relative)"},
		{"\x16\x03\x01\x02\x00\x01\x00 secret\r\n", "(unparsed)", ""},
		{"get http://example.com/ HTTP/1.1\r\n", "(unparsed)", ""},
		{"ABCDEFGHIJKLMNOPQ host:1 HTTP/1.1\r\n", "(unparsed)", ""},
		{"", "", ""},
		{"CONNECT auth.openai.com HTTP/1.1\r\n", "CONNECT", "(malformed)"},
		{"CONNECT secret-token-text:99999 HTTP/1.1\r\n", "CONNECT", "(malformed)"},
		{"CONNECT a_b\x00c:443 HTTP/1.1\r\n", "CONNECT", "(malformed)"},
		{"CONNECT [::1]:443 HTTP/1.1\r\n", "CONNECT", "[::1]:443"},
		{"GET ftp://files.example.com/x HTTP/1.1\r\n", "GET", "(malformed)"},
		{"GET http://bad_host/ HTTP/1.1\r\n", "GET", "(malformed)"},
		{"GET https://api.example.com HTTP/1.1\r\n", "GET", "https://api.example.com"},
	}
	for _, tc := range cases {
		if m, d := Sanitize(tc.in); m != tc.method || d != tc.dest {
			t.Errorf("Sanitize(%q) = %q %q, want %q %q", tc.in, m, d, tc.method, tc.dest)
		}
	}
}

func TestSinkholeJoinsItsWorkersAndCountsLateEvents(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	w, err := record.Create(root, "outbound.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	s, err := OpenSinkhole(clock, w)
	if err != nil {
		t.Fatal(err)
	}
	c, err := new(net.Dialer).DialContext(t.Context(), "tcp", strings.TrimPrefix(s.URL(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("CONNECT auth.openai.com:443 HTTP/1.1\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	status, _ := bufio.NewReader(c).ReadString('\n')
	_ = c.Close()
	if !strings.Contains(status, "403") {
		t.Fatalf("sinkhole answered %q", status)
	}
	idle, err := new(net.Dialer).DialContext(t.Context(), "tcp", strings.TrimPrefix(s.URL(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	time.Sleep(100 * time.Millisecond)
	clock.Start(time.Now())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Late() != 1 {
		t.Fatalf("late events %d, want the idle connection's event counted after the file closed", w.Late())
	}
	got, err := record.Read[record.Outbound](root, "outbound.jsonl")
	if err != nil || len(got) != 1 || got[0].Destination != "auth.openai.com:443" || !got[0].BeforeLoad || got[0].Disposition != "refused" {
		t.Fatalf("outbound %v %v", got, err)
	}
}

func TestConfigUsesPathsRelativeToTheRunRoot(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	c := Config{Listen: "127.0.0.1:1", ShutdownWait: "1m", CallerKey: "k", Accounts: []Account{{ID: "c1", Adapter: "codex", Models: []string{"m"}, Credential: "fake-c1", BaseURL: "http://127.0.0.1:2/backend"}}}
	if err := Write(root, c); err != nil {
		t.Fatal(err)
	}
	b, err := root.ReadFile(ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data_dir: "data"`, `dir: "data/codex"`, `dir: "data/state"`, `dir: "data/ledger"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("config lacks %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), dir) {
		t.Fatalf("config names the absolute run directory:\n%s", b)
	}
}

const (
	codexConvention    = "godwit 0fe88f08 internal/upstreamkit/codexauth/seed.go Fingerprint and ParseSeed"
	codexFixtureSeed   = `{"auth_mode":"chatgpt","tokens":{"access_token":"fake-c1","account_id":"fake-account-c1","id_token":"fake-id-c1","refresh_token":"fake-refresh-c1"},"last_refresh":"2026-01-02T03:04:05Z"}`
	codexFixtureDigest = "17d92d5495f33583606129691c812bc05a3f308585ba45532260ff682756e3b8"
)

func TestCodexTokenFileFollowsTheGodwitSeedConvention(t *testing.T) {
	sum := sha256.Sum256([]byte(codexFixtureSeed))
	if got := hex.EncodeToString(sum[:]); got != codexFixtureDigest {
		t.Fatalf("fixture digest %s, want %s (%s)", got, codexFixtureDigest, codexConvention)
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	c := Config{Listen: "127.0.0.1:1", ShutdownWait: "1m", CallerKey: "k", Accounts: []Account{{ID: "c1", Adapter: "codex", Models: []string{"m"}, Credential: "fake-c1", BaseURL: "http://127.0.0.1:2/backend"}}}
	if err := Write(root, c); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, DataDir, "codex"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("codex dir %v %v (%s)", entries, err, codexConvention)
	}
	name := entries[0].Name()
	seed, err := root.ReadFile(DataDir + "/codex/" + name)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(seed)
	if want := hex.EncodeToString(digest[:]) + ".token"; name != want {
		t.Fatalf("token file %s, want %s (%s)", name, want, codexConvention)
	}
	var auth struct {
		AuthMode string `json:"auth_mode"`
		Tokens   struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			IDToken      string `json:"id_token"`
			AccountID    string `json:"account_id"`
		} `json:"tokens"`
		LastRefresh time.Time `json:"last_refresh"`
	}
	if err := json.Unmarshal(seed, &auth); err != nil {
		t.Fatal(err)
	}
	if auth.AuthMode != "chatgpt" || auth.Tokens.RefreshToken == "" || auth.Tokens.AccessToken != "fake-c1" || auth.Tokens.IDToken == "" || auth.Tokens.AccountID == "" || time.Since(auth.LastRefresh) > time.Hour || time.Until(auth.LastRefresh) > time.Minute {
		t.Fatalf("seed %s lacks a field the %s convention needs", seed, codexConvention)
	}
	acct, err := root.ReadFile(DataDir + "/accounts/c1.json")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Adapter    string `json:"adapter"`
		Credential string `json:"credential"`
		Settings   struct {
			BaseURL string `json:"base_url"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(acct, &body); err != nil {
		t.Fatal(err)
	}
	if body.Adapter != "codex" || body.Credential != string(seed) || body.Settings.BaseURL != "http://127.0.0.1:2/backend" {
		t.Fatalf("account file %s does not carry the seed the token file was named after", acct)
	}
}
