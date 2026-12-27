//go:build live

package systemone_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/plugins/kind/systemone"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)

const (
	envBaseURL = "GODWIT_LIVE_TYPESAFE_BASE_URL"
	envKey     = "GODWIT_LIVE_TYPESAFE_API_KEY"
	envModel   = "GODWIT_LIVE_TYPESAFE_MODEL"
)

func dotenv(t *testing.T) map[string]string {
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
	for _, k := range []string{envBaseURL, envKey, envModel} {
		if vars[k] == "" {
			t.Fatalf(".env has no %s", k)
		}
	}
	return vars
}

type exchange struct {
	status int
	header http.Header
	body   []byte
}

type recorder struct {
	mu   sync.Mutex
	seen []exchange
}

func (rec *recorder) last() exchange {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.seen[len(rec.seen)-1]
}

func (rec *recorder) count() int {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return len(rec.seen)
}

func (rec *recorder) proxy(target *url.URL, logf func(format string, args ...any)) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)

			r.Out.Header.Del("Accept-Encoding")
		},
		ModifyResponse: func(res *http.Response) error {
			b, err := io.ReadAll(res.Body)
			if cerr := res.Body.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return fmt.Errorf("recorder: read the upstream's answer: %w", err)
			}
			rec.mu.Lock()
			rec.seen = append(rec.seen, exchange{status: res.StatusCode, header: res.Header.Clone(), body: b})
			rec.mu.Unlock()
			res.Body = io.NopCloser(bytes.NewReader(b))
			return nil
		},

		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			logf("recorder: forwarding failed: %v", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

func limitHeaders(h http.Header) []string {
	var out []string
	for name := range h {
		l := strings.ToLower(name)
		if l == "retry-after" || strings.Contains(l, "ratelimit") || strings.Contains(l, "rate-limit") {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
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
		parts = append(parts, fmt.Sprintf("%s %d", ev, w.g.Counts()[hook.Key{Slot: engine.SlotEngine, Event: ev}]))
	}
	t.Logf("engine counts: %s", strings.Join(parts, ", "))
}

func TestLiveTypeSafe(t *testing.T) {
	env := dotenv(t)
	key := env[envKey]
	liveModel := env[envModel]

	say := func(format string, args ...any) string {
		s := fmt.Sprintf(format, args...)
		if strings.Contains(s, key) {
			return "<line withheld: it contains the upstream key>"
		}
		return s
	}
	target, err := url.Parse(env[envBaseURL])
	if err != nil {
		t.Fatal("the base URL in .env does not parse")
	}
	rec := &recorder{}
	proxySrv := httptest.NewServer(rec.proxy(target, func(format string, args ...any) { t.Log(say(format, args...)) }))
	t.Cleanup(proxySrv.Close)
	w := newWorld(t, []account.Account{{
		ID: "typesafe", Adapter: typesafe.Name, Models: []string{liveModel},
		Credential: contract.NewCredential([]byte(key)),
		Settings:   []byte(`{"base_url":"` + proxySrv.URL + `"}`),
	}})
	defer logEngineCounts(t, w)

	ok, err := sjson.SetBytes(okRequest(t), "model", liveModel)
	if err != nil {
		t.Fatal(err)
	}
	noInstructions, err := sjson.DeleteBytes(ok, "questions.positive.instructions")
	if err != nil {
		t.Fatal(err)
	}

	var settledBefore int

	send := func(n int, body []byte) (reply, exchange) {
		before := w.m.snapshot()
		settledBefore = len(before.settled)
		start := time.Now()
		r := w.call(body)
		took := time.Since(start)
		if rec.count() != n {
			t.Fatal(say("call %d: the upstream answered %d times, want %d; caller got %d %s", n, rec.count(), n, r.status, r.body))
		}
		up := rec.last()

		m := w.m.snapshot()
		for end := time.Now().Add(2 * time.Second); len(m.settled)+m.refunds == len(before.settled)+before.refunds && time.Now().Before(end); m = w.m.snapshot() {
			time.Sleep(10 * time.Millisecond)
		}

		usage := "none"
		if mine := m.recorded[len(before.recorded):]; len(mine) > 0 {
			u := mine[len(mine)-1]
			usage = fmt.Sprintf("input %v (%s), output %v (%s)",
				u[systemone.InputTokens].Value, u[systemone.InputTokens].Source, u[systemone.OutputTokens].Value, u[systemone.OutputTokens].Source)
		}
		closed := "neither settled nor refunded yet"
		switch {
		case len(m.settled) > len(before.settled):
			closed = "settled"
		case m.refunds > before.refunds:
			closed = "refunded"
		}
		t.Log(say("call %d: %v; upstream status %d, caller status %d; answer model %q, given to the caller as %q; limit headers %v; usage %s; meter %s",
			n, took.Round(time.Millisecond), up.status, r.status, gjson.GetBytes(up.body, "model").String(), gjson.GetBytes(r.body, "model").String(), limitHeaders(up.header), usage, closed))
		return r, up
	}

	success := func(n int, r reply, up exchange) {
		if r.status != http.StatusOK || up.status != http.StatusOK {
			t.Fatal(say("call %d: caller status %d, upstream %d; body %s", n, r.status, up.status, r.body))
		}
		if !bytes.Equal(r.body, up.body) {
			t.Fatal(say("call %d: the caller's body differs from the upstream's:\n%s\n%s", n, r.body, up.body))
		}
		a := gjson.GetBytes(r.body, "answers.positive")
		if a.Get("type").String() != "noul" || a.Get("noul").Type != gjson.Number || a.Get("noul").Float() < 0 || a.Get("noul").Float() > 1 {
			t.Fatal(say("call %d: answers.positive is %s, want a noul in [0,1]", n, a.Raw))
		}
		m := w.m.snapshot()
		if len(m.settled) != settledBefore+1 || len(m.recorded) == 0 {
			t.Fatal(say("call %d: meter journal %v", n, m.journal))
		}
		u := m.recorded[len(m.recorded)-1]
		for _, name := range []string{systemone.InputTokens, systemone.OutputTokens} {
			if q := u[name]; q.Value <= 0 || q.Source != contract.SourceMeasured {
				t.Fatal(say("call %d: %s is %+v, want measured above 0", n, name, q))
			}
		}
	}

	r, up := send(1, ok)
	success(1, r, up)

	r, up = send(2, noInstructions)
	if up.status != http.StatusBadRequest {
		t.Fatal(say("call 2: upstream status %d, want 400; body %s", up.status, up.body))
	}

	if bytes.Contains(r.body, []byte(key)) {
		t.Fatal("call 2: the caller's error body contains the upstream key")
	}
	if r.status != http.StatusBadRequest || !bytes.Equal(r.body, up.body) {
		t.Fatal(say("call 2: the caller's answer is %d %s, want 400 and the upstream's body %s", r.status, r.body, up.body))
	}
	if detail := gjson.GetBytes(r.body, "detail"); detail.Type != gjson.String || detail.String() == "" {
		t.Fatal(say("call 2: the upstream's detail is %s, want a string", detail.Raw))
	}

	r, up = send(3, ok)
	success(3, r, up)

	w.finish()
	if strings.Contains(w.logs.String(), key) {
		t.Fatal("the upstream key is in the logs")
	}
	w.wantFailures(contract.OutcomeRequestRejected)
}
