//go:build live

package chat_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	chatkind "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

const (
	envBaseURL = "GODWIT_LIVE_GLM_BASE_URL"
	envKey     = "GODWIT_LIVE_GLM_API_KEY"
	envModel   = "GODWIT_LIVE_GLM_MODEL"
)

func dotenv(t *testing.T, required ...string) map[string]string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "..", ".env"))
	if err != nil {
		t.Fatalf("open the repository's .env: %v", err)
	}
	defer f.Close() //nolint:errcheck
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatal("a line of .env has no '='")
		}
		vars[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read .env: %v", err)
	}
	if len(required) == 0 {
		required = []string{envBaseURL, envKey, envModel}
	}
	for _, k := range required {
		if vars[k] == "" {
			t.Fatalf(".env has no %s", k)
		}
	}
	return vars
}

func logEngineCounts(t *testing.T, w *world) {
	t.Helper()
	events := []string{
		engine.EventRetry, engine.EventRoundWait, engine.EventRoundWaitTooLong,
		engine.EventAdmissionRejected, engine.EventAdmissionExhausted, engine.EventStalled,
		engine.EventWatchdog, engine.EventKeepalive,
	}
	parts := make([]string, 0, len(events))
	for _, ev := range events {
		parts = append(parts, fmt.Sprintf("%s %d", ev, w.count(engine.SlotEngine, "", ev)))
	}
	t.Logf("engine counts: %s", strings.Join(parts, ", "))
}

func TestLiveGLM(t *testing.T) {
	env := dotenv(t)
	key := env[envKey]
	liveModel := env[envModel]
	clean := func(b []byte) string {
		if strings.Contains(string(b), key) {
			return "<body withheld: it contains the upstream key>"
		}
		return string(b)
	}
	w := newWorld(t, options{accounts: []account.Account{{
		ID: "glm", Adapter: openaicompat.Name, Models: []string{liveModel},
		Credential: contract.NewCredential([]byte(key)),
		Settings:   []byte(`{"base_url":"` + env[envBaseURL] + `"}`),
	}}})
	defer logEngineCounts(t, w)
	body := func(stream bool, extra string) string {
		b := `{"model":"` + liveModel + `","messages":[{"role":"user","content":"回答一个字：好"}],"max_tokens":1024`
		if stream {
			b += `,"stream":true`
		}
		return b + extra + `}`
	}

	usageOf := func(n int) contract.Usage {
		m := w.m.snapshot()
		if len(m.settled) != n || m.refunds != 0 || len(m.recorded) < n {
			t.Fatalf("meter journal %v after call %d, want it settled", m.journal, n)
		}
		u := m.recorded[len(m.recorded)-1]
		for _, name := range []string{chatkind.InputTokens, chatkind.OutputTokens} {
			if q := u[name]; q.Value <= 0 || q.Source != contract.SourceMeasured {
				t.Fatalf("call %d: %s is %+v, want measured above 0", n, name, q)
			}
		}
		return u
	}
	logUsage := func(name string, d time.Duration, u contract.Usage) {
		t.Logf("%s: %v; input %v, output %v, cache read %v, cache write %v", name, d.Round(time.Millisecond),
			val(u, chatkind.InputTokens), val(u, chatkind.OutputTokens),
			val(u, chatkind.CacheReadTokens), val(u, chatkind.CacheWriteTokens))
	}

	start := time.Now()
	r := w.call(body(false, ""))
	d := time.Since(start)
	if r.status != 200 {
		t.Fatalf("non-stream: status %d, body %s", r.status, clean(r.body))
	}
	if gjson.GetBytes(r.body, "choices.0.message.content").String() == "" {
		t.Fatalf("non-stream: no content in %s", clean(r.body))
	}
	logUsage("non-stream", d, usageOf(1))

	for i, tc := range []struct {
		name  string
		extra string
	}{
		{"stream, no usage asked", ""},
		{"stream, usage asked", `,"stream_options":{"include_usage":true}`},
	} {
		start := time.Now()
		r := w.call(body(true, tc.extra))
		d := time.Since(start)
		if r.status != 200 {
			t.Fatalf("%s: status %d, body %s", tc.name, r.status, clean(r.body))
		}
		fs := frames(r.body)
		if len(fs) == 0 || fs[len(fs)-1] != "data: [DONE]\n\n" {
			t.Fatalf("%s: [DONE] is not last: %s", tc.name, clean(r.body))
		}
		var content, usageOnly, withUsage bool
		for _, f := range fs[:len(fs)-1] {
			j := strings.TrimPrefix(strings.TrimSuffix(f, "\n\n"), "data: ")
			if gjson.Get(j, "choices.0.delta.content").String() != "" {
				content = true
			}
			if gjson.Get(j, "usage").Exists() {
				withUsage = true
				if len(gjson.Get(j, "choices").Array()) == 0 {
					usageOnly = true
				}
			}
		}
		if !content {
			t.Fatalf("%s: no content frame: %s", tc.name, clean(r.body))
		}
		if tc.extra == "" && usageOnly {
			t.Fatalf("%s: a usage-only frame reached a caller who did not ask: %s", tc.name, clean(r.body))
		}
		if tc.extra != "" && !withUsage {
			t.Fatalf("%s: no frame with usage: %s", tc.name, clean(r.body))
		}
		t.Logf("%s: %d frames, a frame with usage: %t, a usage-only frame: %t", tc.name, len(fs), withUsage, usageOnly)
		logUsage(tc.name, d, usageOf(i+2))
	}
	w.wantFailures()
	if strings.Contains(w.logs.String(), key) {
		t.Fatal("the upstream key is in the logs")
	}
}

func TestLiveGLMDirectKey(t *testing.T) {
	env := dotenv(t)
	key := env[envKey]
	liveModel := env[envModel]
	clean := func(b []byte) string {
		if strings.Contains(string(b), key) {
			return "<body withheld: it contains the upstream key>"
		}
		return string(b)
	}
	const godwitKey = "tok-live-direct"
	w := newWorld(t, options{
		accounts: []account.Account{{
			ID: "glm-template", Adapter: openaicompat.Name, Models: []string{liveModel}, Template: true,
			Settings: []byte(`{"base_url":"` + env[envBaseURL] + `"}`),
		}},
		authCfg: `{"keys":[{"id":"live-direct","key":"` + godwitKey + `","direct_key":true}]}`,
		eng:     engine.Options{AllowDirectKeys: true},
	})
	defer logEngineCounts(t, w)
	body := `{"model":"` + liveModel + `","messages":[{"role":"user","content":"回答一个字：好"}],"max_tokens":1024}`

	start := time.Now()
	r := w.callHeaders(body, map[string]string{
		contract.HeaderKey:       godwitKey,
		contract.HeaderDirectKey: "true",
		"Authorization":          "Bearer " + key,
	})
	d := time.Since(start)
	if r.status != 200 {
		t.Fatalf("status %d, body %s", r.status, clean(r.body))
	}
	if gjson.GetBytes(r.body, "choices.0.message.content").String() == "" {
		t.Fatalf("no content in %s", clean(r.body))
	}

	if w.logsHold(key) {
		t.Fatal("the upstream key is in the logs, the bytes written or the records")
	}

	m := w.m.snapshot()
	if len(m.settled) != 1 || m.refunds != 0 || len(m.recorded) == 0 || len(m.calls) != 1 {
		t.Fatalf("meter journal %v, want one Reserve for one call and one Settle", m.journal)
	}
	if c := m.calls[0]; !c.DirectKey || c.Caller.KeyID != "live-direct" {
		t.Fatalf("Reserve was given DirectKey %t for key %q, want a marked call of live-direct", c.DirectKey, c.Caller.KeyID)
	}
	u := m.recorded[len(m.recorded)-1]
	for _, name := range []string{chatkind.InputTokens, chatkind.OutputTokens} {
		if q := u[name]; q.Value <= 0 || q.Source != contract.SourceMeasured {
			t.Fatalf("%s is %+v, want measured above 0", name, q)
		}
	}
	t.Logf("direct key: %v; input %v, output %v, cache read %v, cache write %v", d.Round(time.Millisecond),
		val(u, chatkind.InputTokens), val(u, chatkind.OutputTokens),
		val(u, chatkind.CacheReadTokens), val(u, chatkind.CacheWriteTokens))

	var attempts []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordAttempt {
			attempts = append(attempts, rec)
		}
	}
	if len(attempts) != 1 || !attempts[0].DirectKey || attempts[0].AccountID != "glm-template" {
		t.Fatalf("attempt records %+v, want one marked DirectKey for the template account", attempts)
	}
	w.wantFailures()
	if n := w.count(engine.SlotEngine, "", engine.EventAccountFail) + w.count(engine.SlotEngine, "", engine.EventAccountQuota); n != 0 {
		t.Fatalf("the engine told the account table about the template account %d times", n)
	}
}

type liveStreamTiming struct {
	mu                                  sync.Mutex
	started, firstContent, lastProgress time.Time
	maxGap                              time.Duration
}

type liveTimedUpstream struct {
	contract.Upstream
	timing *liveStreamTiming
}

func (u liveTimedUpstream) ReleaseThinking(a contract.UpstreamAccount, model string) (bool, error) {
	r, ok := u.Upstream.(contract.ThinkingReleaser)
	if !ok {
		return false, nil
	}
	return r.ReleaseThinking(a, model) //nolint:wrapcheck
}

func (u liveTimedUpstream) Send(ctx context.Context, call *contract.Call, at *contract.Attempt, a contract.UpstreamAccount) (contract.Reply, error) {
	r, err := u.Upstream.Send(ctx, call, at, a)
	if err == nil && r.Stream != nil {
		r.Stream = liveTimedStream{EventStream: r.Stream, timing: u.timing}
	}
	return r, err //nolint:wrapcheck
}

type liveTimedStream struct {
	contract.EventStream
	timing *liveStreamTiming
}

func (s liveTimedStream) Next() (contract.Event, error) {
	ev, err := s.EventStream.Next()
	if err == nil {
		now := time.Now()
		s.timing.mu.Lock()
		defer s.timing.mu.Unlock()
		if ev.Class.CountsAsContent() && s.timing.firstContent.IsZero() {
			s.timing.firstContent = now
		}
		if ev.Class.RefreshesWatchdog() {
			if !s.timing.lastProgress.IsZero() {
				s.timing.maxGap = max(s.timing.maxGap, now.Sub(s.timing.lastProgress))
			}
			s.timing.lastProgress = now
		}
	}
	return ev, err //nolint:wrapcheck
}

func TestLiveGLMLongStream(t *testing.T) {
	env := dotenv(t)
	key, liveModel := env[envKey], env[envModel]
	timing := &liveStreamTiming{}
	w := newWorld(t, options{
		accounts: []account.Account{{
			ID: "glm-long", Adapter: openaicompat.Name, Models: []string{liveModel},
			Credential: contract.NewCredential([]byte(key)),
			Settings:   []byte(`{"base_url":"` + env[envBaseURL] + `"}`),
		}},
		wrapUp: func(u contract.Upstream) contract.Upstream {
			return liveTimedUpstream{Upstream: u, timing: timing}
		},
	})
	defer logEngineCounts(t, w)
	body := `{"model":"` + liveModel + `","stream":true,"messages":[{"role":"user","content":"用300字介绍斑尾塍鹬的迁徙"}],"max_tokens":2048}`
	timing.started = time.Now()
	res := w.post(context.Background(), body)
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Errorf("close the caller stream: %v", err)
		}
	}()
	if res.StatusCode != 200 {
		t.Fatalf("long stream: status %d", res.StatusCode)
	}
	var contentEvents int
	var done, streamError bool
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			done = true
			continue
		}
		streamError = streamError || gjson.Get(data, "error").Exists()
		if gjson.Get(data, "choices.0.delta.content").String() != "" {
			contentEvents++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal("read the caller stream failed")
	}
	w.finish()
	if w.logsHold(key) {
		t.Fatal("the upstream key is in the logs, written bytes or records")
	}
	w.wantFailures()
	if !done || streamError || contentEvents < 10 {
		t.Fatalf("long stream: done %t, error %t, content events %d; want success and at least 10", done, streamError, contentEvents)
	}
	if n := w.count(engine.SlotEngine, "", engine.EventWatchdog); n != 0 {
		t.Fatalf("long stream: watchdog count %d, want 0", n)
	}
	timing.mu.Lock()
	defer timing.mu.Unlock()
	if timing.firstContent.IsZero() || timing.lastProgress.IsZero() {
		t.Fatal("long stream: missing upstream progress timestamps")
	}
	t.Logf("long stream: elapsed %v, caller content events %d, first content after request %v, maximum upstream progress gap %v",
		time.Since(timing.started).Round(time.Millisecond), contentEvents,
		timing.firstContent.Sub(timing.started).Round(time.Millisecond), timing.maxGap.Round(time.Millisecond))
}
