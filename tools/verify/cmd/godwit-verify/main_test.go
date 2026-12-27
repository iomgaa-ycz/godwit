package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/load"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/report"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/scenario"
)

var t0 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

var ledgerName = map[string]string{"chat": "openai-chat", "messages": "anthropic-messages", "responses": "openai-responses"}

type synth struct {
	ingress  string
	accounts []string
	cooldown bool
	failLast bool
	sha      string
	runID    string
	seed     uint64
	duration time.Duration
}

func writeLines(t *testing.T, root *os.Root, name string, rows ...any) {
	t.Helper()
	var b bytes.Buffer
	for _, r := range rows {
		j, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(j, '\n'))
	}
	if err := root.WriteFile(name, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

var adapterOf = map[string]string{"chat": "openai-compat", "messages": "anthropic", "responses": "codex"}

func makeRun(t *testing.T, dir string, s synth) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "data", "ledger"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	sc := scenario.Held(s.ingress, len(s.accounts))
	raw, err := scenario.Canonical(sc)
	if err != nil {
		t.Fatal(err)
	}
	if s.duration != 0 {
		raw = bytes.Replace(raw, []byte(fmt.Sprintf(`"duration": %d`, sc.Duration)), []byte(fmt.Sprintf(`"duration": %d`, s.duration)), 1)
	}
	if err := root.WriteFile("scenario.json", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.sha == "" {
		s.sha = "abc123"
	}
	if s.runID == "" {
		s.runID = map[string]string{"chat": "0000aaa1", "messages": "0000aaa2", "responses": "0000aaa3"}[s.ingress]
	}
	sec := int64(time.Second)
	cutoff := int64(sc.Duration) + int64(time.Millisecond)
	stop := check.Shutdown{SignalNS: cutoff + sec, Drain: 200 * time.Millisecond, Limit: 2 * time.Minute}
	meta := report.Meta{
		RunID: s.runID, Scene: sc.Name, Ingress: s.ingress, BinarySHA256: s.sha, Seed: sc.Seed, CheckerVersion: check.Version, Started: t0, PlannedLoad: sc.Duration,
		ActualLoad: time.Duration(cutoff), CutoffNS: cutoff, LastCompletion: 51 * sec, ExitNS: stop.SignalNS + int64(stop.Drain), Isolation: check.IsolationVerified, ClockTicks: 100,
	}
	if s.seed != 0 {
		meta.Seed = s.seed
	}
	if err := record.WriteJSON(root, "meta.json", meta); err != nil {
		t.Fatal(err)
	}
	if err := record.WriteJSON(root, "shutdown.json", stop); err != nil {
		t.Fatal(err)
	}
	var intents, clients, ups, ledger, samples []any
	ledger = append(ledger, map[string]any{"version": 1, "record": record.LedgerRecord{Kind: "process", At: t0, Process: &record.LedgerProcess{Phase: "start"}}})
	ordinals := map[string]uint64{}
	for a, acct := range s.accounts {
		marker := fakeup.Marker(s.runID, "held", a, 1)
		session := fmt.Sprintf("held-%d", a)
		id, rid := fmt.Sprintf("call-%d", a), fmt.Sprintf("up-%d", a)
		start := 5 * sec
		intents = append(intents, record.Intent{Marker: marker, Job: "held", Agent: a, Seq: 1, Ingress: s.ingress, Model: "pool-model", Session: session, AtNS: start})
		cl := record.Client{
			Marker: marker, Job: "held", Agent: a, Seq: 1, Ingress: s.ingress, Model: "pool-model", Session: session, Policy: "standard", StartNS: start, HeaderNS: start + 15*sec, FirstByteNS: start + 15*sec,
			FirstContentNS: start + 45*sec, EndNS: start + 46*sec, Status: 200, CallID: id, Account: acct, Outcome: "success", Terminal: "done",
			KeepaliveNS: []int64{start + 15*sec, start + 30*sec}, MaxGapNS: 15 * sec, ContentFrames: 10, ContentBytes: fakeup.Bytes(10),
		}
		rec := record.LedgerRecord{Kind: "call_end", At: t0.Add(time.Duration(start + 46*sec - sec/1000)), CallID: id, Outcome: "success", Status: 200, Call: &record.LedgerCall{
			Start: t0.Add(time.Duration(start + sec/1000)), Model: "pool-model", Session: session, Ingress: ledgerName[s.ingress], Stream: true, Policy: "standard", Stop: "answered",
			Attempts: []record.LedgerAttempt{{Seq: 1, Account: acct, Adapter: adapterOf[s.ingress], Admission: "immediate", Start: t0.Add(time.Duration(start + 2*sec/1000)), Sent: true, End: "answered", RequestID: rid}},
		}}
		if s.failLast && a == len(s.accounts)-1 {
			cl.Terminal, cl.Outcome, cl.ErrorCode, cl.ErrorShape, cl.FirstContentNS, cl.ContentBytes, cl.ContentFrames, cl.Account = "error", "exhausted", "no_sources", true, 0, 0, 0, ""
			rec.Outcome, rec.Call.Code, rec.Call.Stop = "exhausted", "no_sources", "final_failure"
		}
		clients = append(clients, cl)
		ups = append(ups, record.Upstream{
			RequestID: rid, Marker: marker, Account: acct, Protocol: s.ingress, Model: "pool-model", Stream: true, Fault: "ok", Status: 200,
			ArriveNS: start + sec/100 + int64(a)*sec/1000, FirstNS: start + 45*sec - sec/100, LastNS: start + 46*sec - sec/50, EndNS: start + 46*sec - sec/100, ContentBytes: fakeup.Bytes(10), ContentFrames: 10,
			Draw: &record.Draw{Ordinal: ordinals[acct], Mode: fakeup.Base(sc.Upstream)},
		})
		ordinals[acct]++
		ledger = append(ledger, map[string]any{"version": 1, "record": rec})
	}
	if s.cooldown {
		ledger = append(ledger, map[string]any{"version": 1, "record": record.LedgerRecord{Kind: "account_change", At: t0.Add(time.Second), AccountID: "h4", AccountChange: &record.LedgerChange{Transition: "cooldown", Order: 1, Reason: "source_dead", Until: t0.Add(30 * time.Minute)}}})
	}
	ledger = append(ledger, map[string]any{"version": 1, "record": record.LedgerRecord{Kind: "process", At: t0.Add(time.Duration(meta.ExitNS)), Process: &record.LedgerProcess{Phase: "stop", Drained: true}}})
	for i := range 15 {
		samples = append(samples, record.Sample{TNS: sec + int64(i)*5*sec, RSSKiB: 1000 + int64(i), UTimeTicks: int64(i)})
	}
	writeLines(t, root, "intents.jsonl", intents...)
	writeLines(t, root, "client.jsonl", clients...)
	writeLines(t, root, "upstream.jsonl", ups...)
	writeLines(t, root, "events.jsonl")
	writeLines(t, root, "outbound.jsonl")
	writeLines(t, root, "samples.jsonl", samples...)
	writeLines(t, root, "data/ledger/2026-12-25.jsonl", ledger...)
	var out bytes.Buffer
	if err := evaluate(root, root, filepath.Base(dir), false, false, &out); err != nil && !s.failLast && s.seed == 0 && s.duration == 0 {
		t.Fatalf("the synthetic run is not accepted: %v\n%s", err, out.String())
	}
	return dir
}

func readIn(t *testing.T, dir, name string) []byte {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	b, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeIn(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(name, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func rewrite(t *testing.T, dir, name, old, repl string) {
	t.Helper()
	b := readIn(t, dir, name)
	if !bytes.Contains(b, []byte(old)) {
		t.Fatalf("%s has no %q", name, old)
	}
	writeIn(t, dir, name, bytes.Replace(b, []byte(old), []byte(repl), 1))
}

func cli(args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String() + errb.String()
}

func three(t *testing.T, mut func(ingress string, s *synth)) []string {
	t.Helper()
	base := t.TempDir()
	var dirs []string
	for _, in := range []string{load.IngressChat, load.IngressMessages, load.IngressResponses} {
		s := synth{ingress: in, accounts: []string{"h1", "h2", "h3", "h1"}, cooldown: true}
		if mut != nil {
			mut(in, &s)
		}
		dirs = append(dirs, makeRun(t, filepath.Join(base, in), s))
	}
	return dirs
}

func TestParityAccountRowsFollowTheTrustedScene(t *testing.T) {
	sc := scenario.Demo(load.IngressChat)
	modes := sc.Modes()
	base, rate := modes["a5"][0].Mode, modes["a1"][1].Mode
	row := func(acct, fault string, status int, n uint64, m record.Mode) record.Upstream {
		return record.Upstream{Account: acct, Model: "pool-model", Stream: true, Fault: fault, Status: status, ArriveNS: int64(20 * time.Second), LastNS: int64(20*time.Second + 1), EndNS: int64(20*time.Second + 1), Draw: &record.Draw{Ordinal: n, Mode: m}}
	}
	quiet := &runData{sc: sc, in: sc.Input()}
	quiet.in.Upstream = []record.Upstream{row("a1", "rate429", 429, 40, rate)}
	drawn := &runData{sc: sc, in: sc.Input()}
	drawn.in.Upstream = append(slices.Clone(quiet.in.Upstream), row("a5", "err5xx", 503, 115, base))
	a, b := report.Behaviour(quiet.in), report.Behaviour(drawn.in)
	if len(a) != 8 || a["a5"].Shape != "absent" || b["a5"].Shape != "present; faults none; episodes none" || b["a5"].Draws["#115 mode 0 pool-model"] != "5xx" {
		t.Fatalf("a seeded 5xx on a5 must be keyed by its draw, not compared as a fault: %+v / %+v", a["a5"], b["a5"])
	}
	if !strings.Contains(a["a1"].Shape, "faults 429") || len(a["a1"].Draws) != 0 || a["a2"].Shape != "absent" {
		t.Fatalf("the scripted 429 on a1 must be compared: %q %v, a2 %q", a["a1"].Shape, a["a1"].Draws, a["a2"].Shape)
	}
}

func TestParityExitStatus(t *testing.T) {
	dirs := three(t, nil)
	if code, out := cli(append([]string{"parity", "-out", filepath.Join(t.TempDir(), "p.md")}, dirs...)...); code != 0 {
		t.Fatalf("clean parity exit %d: %s", code, out)
	}
	cases := []struct {
		name     string
		code     int
		contains string
		mut      func(in string, s *synth)
		after    func(t *testing.T, dirs []string)
	}{
		{"lost account", 1, "parity row(s) differ", func(in string, s *synth) {
			if in == load.IngressMessages {
				s.accounts = []string{"h1", "h2", "h1", "h1"}
			}
		}, nil},
		{"missing cooldown episode", 1, "parity row(s) differ", func(in string, s *synth) { s.cooldown = in != load.IngressResponses }, nil},
		{"wrong code", 1, "parity row(s) differ", func(in string, s *synth) { s.failLast = in == load.IngressChat }, nil},
		{"mismatched binary", 2, "incompatible builds", func(in string, s *synth) {
			if in == load.IngressResponses {
				s.sha = "def456"
			}
		}, nil},
		{"duplicate run id", 2, "repeats run", func(_ string, s *synth) { s.runID = "0000beef" }, nil},
		{"different seed", 2, "meta.json describes held-4/messages seed 99", func(in string, s *synth) {
			if in == load.IngressMessages {
				s.seed = 99
			}
		}, nil},
		{"different workload", 2, "scenario.json differs from scene held-4 for ingress responses as this checker defines it", func(in string, s *synth) {
			if in == load.IngressResponses {
				s.duration = 7 * time.Minute
			}
		}, nil},
		{"one ingress twice", 2, "chat, messages and responses once each", func(in string, s *synth) {
			if in == load.IngressResponses {
				s.ingress, s.runID = load.IngressChat, "0000aaa4"
			}
		}, nil},
		{"run recorded by another checker", 2, "re-run it", nil, func(t *testing.T, dirs []string) {
			rewrite(t, dirs[1], "meta.json", check.Version, "verify-0")
		}},
		{"stale verdict", 2, "stale verdict", nil, func(t *testing.T, dirs []string) {
			rewrite(t, dirs[1], "check.json", `"all_accepted": true`, `"all_accepted": false`)
		}},
		{"stale checker", 2, "re-run it", nil, func(t *testing.T, dirs []string) {
			rewrite(t, dirs[2], "check.json", check.Version, "verify-0")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dirs := three(t, tc.mut)
			if tc.after != nil {
				tc.after(t, dirs)
			}
			code, out := cli(append([]string{"parity", "-out", filepath.Join(t.TempDir(), "p.md")}, dirs...)...)
			if code != tc.code || !strings.Contains(out, tc.contains) {
				t.Fatalf("exit %d, want %d containing %q: %s", code, tc.code, tc.contains, out)
			}
		})
	}
	dirs = three(t, nil)
	if code, out := cli("parity", "-out", filepath.Join(t.TempDir(), "p.md"), dirs[0], dirs[1], dirs[1]); code != 2 || !strings.Contains(out, "given twice") {
		t.Fatalf("duplicate directory: %d %s", code, out)
	}
	if code, out := cli("parity", "-out", filepath.Join(t.TempDir(), "p.md"), dirs[0], dirs[1]); code != 2 || !strings.Contains(out, "exactly three runs") {
		t.Fatalf("two runs: %d %s", code, out)
	}
	if code, out := cli("parity", "-exploratory", "-out", filepath.Join(t.TempDir(), "p.md"), dirs[0], dirs[1]); code != 0 {
		t.Fatalf("exploratory: %d %s", code, out)
	}
}

func TestCheckNeverOverwritesAndComparesWithTheFrozenVerdict(t *testing.T) {
	dir := three(t, nil)[0]
	frozen := readIn(t, dir, "check.json")
	out := filepath.Join(t.TempDir(), "recheck")
	if code, msg := cli("check", "-dir", dir, "-out", out); code != 0 || !strings.Contains(msg, "matches the frozen check file byte for byte") {
		t.Fatalf("recheck: %d %s", code, msg)
	}
	if code, msg := cli("check", "-dir", dir, "-out", out); code != 2 || !strings.Contains(msg, "exists") {
		t.Fatalf("reuse of a destination: %d %s", code, msg)
	}
	if code, _ := cli("check", "-dir", dir); code != 2 {
		t.Fatalf("check without -out exited %d", code)
	}
	if code, msg := cli("check", "-dir", dir, "-out", t.TempDir()); code != 2 || !strings.Contains(msg, "exists") {
		t.Fatalf("existing empty destination: %d %s", code, msg)
	}
	bare := three(t, nil)[1]
	if err := os.Remove(filepath.Join(bare, "check.json")); err != nil {
		t.Fatal(err)
	}
	if code, msg := cli("check", "-dir", bare, "-out", filepath.Join(t.TempDir(), "nofrozen")); code != 1 || !strings.Contains(msg, "NO FROZEN VERDICT TO COMPARE") {
		t.Fatalf("no frozen verdict: %d %s", code, msg)
	}
	if after := readIn(t, dir, "check.json"); !bytes.Equal(after, frozen) {
		t.Fatal("the frozen verdict changed")
	}
	lines := strings.SplitAfter(string(readIn(t, dir, "client.jsonl")), "\n")
	writeIn(t, dir, "client.jsonl", []byte(lines[0]))
	if code, msg := cli("check", "-dir", dir, "-out", filepath.Join(t.TempDir(), "again")); code != 1 || !strings.Contains(msg, "DIFFERS FROM THE FROZEN CHECK FILE") {
		t.Fatalf("tampered run: %d %s", code, msg)
	}
	writeIn(t, dir, "client.jsonl", []byte(strings.TrimSuffix(lines[0], "\n")))
	if code, msg := cli("check", "-dir", dir, "-out", filepath.Join(t.TempDir(), "cut")); code != 2 || !strings.Contains(msg, "truncated") {
		t.Fatalf("truncated evidence: %d %s", code, msg)
	}
}

func TestIsolationNeedsOnlyALiveLoopback(t *testing.T) {
	lo := net.Interface{Name: "lo", Flags: net.FlagLoopback | net.FlagUp}
	for _, c := range []struct {
		name string
		ifs  []net.Interface
		want string
	}{
		{"loopback up", []net.Interface{lo}, ""},
		{"loopback down", []net.Interface{{Name: "lo", Flags: net.FlagLoopback}}, "loopback is down"},
		{"no interface", nil, "loopback is down"},
		{"another interface", []net.Interface{lo, {Name: "eth0", Flags: net.FlagUp}}, "interface eth0 is not loopback"},
	} {
		_, err := isolation(c.ifs)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestRunRefusesWithoutNetworkIsolation(t *testing.T) {
	if _, err := isolated(); err == nil {
		t.Skip("the test itself runs in an isolated namespace")
	}
	out := filepath.Join(t.TempDir(), "run")
	code, msg := cli("run", "-scene", "held", "-godwit", "/bin/true", "-out", out)
	if code != 2 || !strings.Contains(msg, "network isolation unavailable") {
		t.Fatalf("exit %d: %s", code, msg)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("the refused run created its output directory")
	}
}

func fakeGateway(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-godwit")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho $$ > \"$(/bin/pwd)/pid-$1\"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	return p
}

func executeWith(t *testing.T, bin string) (string, error) {
	t.Helper()
	dir, err := fresh(filepath.Join(t.TempDir(), "run"))
	if err != nil {
		t.Fatal(err)
	}
	priv, err := fresh(dir + ".private")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	meta := report.Meta{RunID: "0000abcd"}
	return dir, execute(scenario.Held(load.IngressChat, 2), dir, root, bin, "", priv, &meta)
}

func gone(t *testing.T, dir string) {
	t.Helper()
	pid, _ := strconv.Atoi(strings.TrimSpace(string(readIn(t, dir, "pid-serve"))))
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("gateway %d still running after execute returned", pid)
	}
	for _, f := range []string{"upstream.jsonl", "client.jsonl", "intents.jsonl", "samples.jsonl", "events.jsonl", "outbound.jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func TestExecuteCleansUpAfterAnEarlyExit(t *testing.T) {
	dir, err := executeWith(t, fakeGateway(t, "echo bad config >&2\nexit 3\n"))
	if err == nil || !strings.Contains(err.Error(), "exited before it listened") || !strings.Contains(err.Error(), "bad config") {
		t.Fatalf("execute: %v", err)
	}
	gone(t, dir)
}

func TestExecuteCleansUpAfterAFailedReadiness(t *testing.T) {
	old := readyTimeout
	readyTimeout = 300 * time.Millisecond
	defer func() { readyTimeout = old }()
	dir, err := executeWith(t, fakeGateway(t, "trap '' TERM\nwhile :; do sleep 0.05; done\n"))
	if err == nil || !strings.Contains(err.Error(), "did not listen in time") {
		t.Fatalf("execute: %v", err)
	}
	gone(t, dir)
}

func TestPublishedFilesNameNoMachineRoot(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	roots := map[string]string{"the run directory": dir}
	if err := root.WriteFile("clean.jsonl", []byte("{\"path\":\"data/ledger\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := scanRoots(root, roots); err != nil {
		t.Fatal(err)
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	for range 20 {
		_, _ = w.Write([]byte("opened " + dir + "/data\n"))
	}
	_ = w.Close()
	if bytes.Contains(z.Bytes(), []byte(dir)) {
		t.Fatal("the compressed fixture stores the path verbatim")
	}
	if err := root.WriteFile("2026-12-25.jsonl.gz", z.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := scanRoots(root, roots); err == nil || !strings.Contains(err.Error(), "not relocatable") {
		t.Fatalf("compressed machine path: %v", err)
	}
	priv := t.TempDir()
	if err := os.WriteFile(filepath.Join(priv, "godwit.raw.log"), []byte("data dir "+dir+"/data, private "+priv+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	if err := publishLog(sub, priv, dir, "/opt/bin/godwit"); err != nil {
		t.Fatal(err)
	}
	b, _ := sub.ReadFile("godwit.log")
	if string(b) != "data dir ./data, private <private>\n" {
		t.Fatalf("published log %q", b)
	}
}

func rewriteAll(t *testing.T, dir, name, old, repl string) {
	t.Helper()
	b := readIn(t, dir, name)
	if !bytes.Contains(b, []byte(old)) {
		t.Fatalf("%s has no %q", name, old)
	}
	writeIn(t, dir, name, bytes.ReplaceAll(b, []byte(old), []byte(repl)))
}

func TestTamperedCopiesFailCheckAndParity(t *testing.T) {
	cases := []struct {
		name    string
		mut     func(t *testing.T, dir string)
		refresh bool
	}{
		{"meta relabelled", func(t *testing.T, d string) {
			rewrite(t, d, "meta.json", `"ingress": "messages"`, `"ingress": "responses"`)
		}, true},
		{"scene and meta relabelled", func(t *testing.T, d string) {
			rewrite(t, d, "meta.json", `"ingress": "messages"`, `"ingress": "responses"`)
			rewriteAll(t, d, "scenario.json", `"ingress": "messages"`, `"ingress": "responses"`)
		}, true},
		{"upstream protocol relabelled", func(t *testing.T, d string) {
			rewriteAll(t, d, "upstream.jsonl", `"protocol":"messages"`, `"protocol":"responses"`)
		}, true},
		{"changed adapter", func(t *testing.T, d string) {
			rewriteAll(t, d, "data/ledger/2026-12-25.jsonl", `"Adapter":"anthropic"`, `"Adapter":"codex"`)
		}, true},
		{"session drift", func(t *testing.T, d string) {
			rewrite(t, d, "data/ledger/2026-12-25.jsonl", `"Session":"held-1"`, `"Session":"unrelated"`)
		}, true},
		{"blank request id", func(t *testing.T, d string) {
			rewrite(t, d, "upstream.jsonl", `"request_id":"up-1"`, `"request_id":""`)
		}, true},
		{"empty samples", func(t *testing.T, d string) { writeIn(t, d, "samples.jsonl", nil) }, true},
		{"a second use of stall-short", func(t *testing.T, d string) {
			rewrite(t, d, "scenario.json", `"name": "held-4",`, `"name": "held-4", "expect": {"no_outbound": "fail"}, "reproduce": {"no_outbound": "stall-short"},`)
		}, true},
		{"shutdown_drain suppressed", func(t *testing.T, d string) {
			rewrite(t, d, "scenario.json", `"name": "held-4",`, `"name": "held-4", "inapplicable": ["shutdown_drain"],`)
		}, true},
		{"raised drain limit", func(t *testing.T, d string) {
			rewrite(t, d, "shutdown.json", `"limit": 120000000000`, `"limit": 400000000000`)
		}, true},
		{"unconfirmed refusal", func(t *testing.T, d string) {
			writeIn(t, d, "outbound.jsonl", []byte(`{"t_ns":20000000000,"method":"CONNECT","destination":"auth.openai.com:443","disposition":"unknown"}`+"\n"))
		}, true},
		{"isolation removed", func(t *testing.T, d string) {
			rewrite(t, d, "meta.json", `"isolation": "`+check.IsolationVerified+`"`, `"isolation": ""`)
		}, true},
		{"actual load 1 ns", func(t *testing.T, d string) {
			rewrite(t, d, "meta.json", `"actual_load": 70001000000`, `"actual_load": 1`)
		}, true},
		{"delayed exit", func(t *testing.T, d string) {
			rewrite(t, d, "meta.json", `"exit_ns": 71201000000`, `"exit_ns": 76201000000`)
		}, true},
		{"stale aggregate", func(t *testing.T, d string) {
			rewrite(t, d, "check.json", `"all_accepted": true`, `"all_accepted": false`)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dirs := three(t, nil)
			tc.mut(t, dirs[1])
			fresh := filepath.Join(t.TempDir(), "fresh")
			if code, out := cli("check", "-dir", dirs[1], "-out", fresh); code == 0 {
				t.Fatalf("check accepted the tampered copy: %s", out)
			}
			parity := func(label string) {
				if code, out := cli(append([]string{"parity", "-out", filepath.Join(t.TempDir(), "p.md")}, dirs...)...); code == 0 {
					t.Fatalf("parity accepted the tampered copy with the %s verdict: %s", label, out)
				}
			}
			parity("frozen")
			if b, err := os.ReadFile(filepath.Clean(filepath.Join(fresh, "check.json"))); err == nil && tc.refresh {
				if bytes.Contains(b, []byte(`"all_accepted": true`)) {
					t.Fatal("the fresh verdict accepts the tampered copy")
				}
				writeIn(t, dirs[1], "check.json", b)
				parity("refreshed")
			}
		})
	}
}

func TestPrivateOutputMustLieOutsideTheRun(t *testing.T) {
	base := t.TempDir()
	for _, c := range []struct{ out, private string }{
		{filepath.Join(base, "run"), filepath.Join(base, "run", "priv")},
		{filepath.Join(base, "run"), filepath.Join(base, "run")},
		{filepath.Join(base, "run", "inner"), filepath.Join(base, "run")},
	} {
		if _, _, err := placement(c.out, c.private); err == nil || !strings.Contains(err.Error(), "equal or nested") {
			t.Errorf("placement(%s, %s) = %v", c.out, c.private, err)
		}
	}
	if o, p, err := placement(filepath.Join(base, "run"), ""); err != nil || p != o+".private" {
		t.Fatalf("default private directory: %s %s %v", o, p, err)
	}
}

func TestReleaseSetBindsBuildSceneSeedAndWorkload(t *testing.T) {
	ingresses := []string{load.IngressChat, load.IngressMessages, load.IngressResponses}
	set := func(durations ...time.Duration) ([]report.Run, []scenario.Scenario) {
		var runs []report.Run
		var scenes []scenario.Scenario
		for i, in := range ingresses {
			sc := scenario.Tier(in, 2, durations[i], "open")
			scenes = append(scenes, sc)
			runs = append(runs, report.Run{Meta: report.Meta{Scene: sc.Name, Seed: sc.Seed, Ingress: in, BinarySHA256: "b"}})
		}
		return runs, scenes
	}
	same := []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	runs, scenes := set(same...)
	if err := releaseSet(runs, scenes); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, want string
		mut        func(runs []report.Run, scenes []scenario.Scenario) ([]report.Run, []scenario.Scenario)
	}{
		{"another build", "incompatible builds", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			r[1].Meta.BinarySHA256 = "c"
			return r, s
		}},
		{"another seed", "different scenes or seeds", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			r[2].Meta.Seed++
			return r, s
		}},
		{"another scene name", "different scenes or seeds", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			r[1].Meta.Scene = "tier-3-open"
			return r, s
		}},
		{"same tier scene for a different duration", "differ in workload or policy beyond the ingress", func(_ []report.Run, _ []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			return set(5*time.Minute, 5*time.Minute, 10*time.Minute)
		}},
		{"no digest", "has no binary digest", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			for i := range r {
				r[i].Meta.BinarySHA256 = ""
			}
			return r, s
		}},
		{"two runs", "exactly three runs", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			return r[:2], s[:2]
		}},
		{"one ingress twice", "chat, messages and responses once each", func(r []report.Run, s []scenario.Scenario) ([]report.Run, []scenario.Scenario) {
			r[2].Meta.Ingress = load.IngressChat
			return r, s
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, s := tc.mut(set(same...))
			if err := releaseSet(r, s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("releaseSet = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRunAndCheckRefuseWhatTheyWouldMisread(t *testing.T) {
	out := filepath.Join(t.TempDir(), "o")
	for _, c := range []struct {
		want string
		more []string
	}{
		{"unexpected argument", []string{"-scene", "stall", "extra"}},
		{"not one of the known values", []string{"-ingress", "bogus"}},
		{"not one of the known values", []string{"-scene", "tier", "-mode", "bogus"}},
		{"runs only on the chat ingress", []string{"-scene", "rpm-continuation", "-ingress", "messages"}},
	} {
		if code, msg := cli(append([]string{"run", "-godwit", "/bin/true", "-out", out}, c.more...)...); code != 2 || !strings.Contains(msg, c.want) {
			t.Errorf("run %v: %d %s", c.more, code, msg)
		}
	}
	if code, msg := cli("check", "-dir", t.TempDir(), "-out", out, "extra"); code != 2 || !strings.Contains(msg, "unexpected argument") {
		t.Errorf("check with a stray argument: %d %s", code, msg)
	}
}

func TestAGatewayThatDidNotStopCleanlyIsNotAccepted(t *testing.T) {
	for _, c := range []struct{ old, repl string }{{`"exit": 0`, `"exit": 3`}, {`"killed": false`, `"killed": true`}, {`"killed": false`, `"killed": false, "signal_error": "x"`}} {
		dir := three(t, nil)[0]
		rewrite(t, dir, "shutdown.json", c.old, c.repl)
		if code, msg := cli("check", "-dir", dir, "-out", filepath.Join(t.TempDir(), "x")); code != 1 || !strings.Contains(msg, "did not stop cleanly") {
			t.Errorf("%s: %d %s", c.repl, code, msg)
		}
	}
}

func TestPublishLogNamesTheDefaultPrivateLayoutOnlyAsPrivate(t *testing.T) {
	base := t.TempDir()
	dir, private := filepath.Join(base, "run"), filepath.Join(base, "run.private")
	for _, d := range []string{dir, private} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(private, "godwit.raw.log"), []byte("in "+dir+"/data and "+private+"/x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := publishLog(root, private, dir, "/gw"); err != nil {
		t.Fatal(err)
	}
	if got := string(readIn(t, dir, "godwit.log")); got != "in ./data and <private>/x" {
		t.Fatalf("published log %q", got)
	}
}
