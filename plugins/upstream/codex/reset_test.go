package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type resetClock struct{ nanos atomic.Int64 }

func (c *resetClock) now() time.Time      { return time.Unix(0, c.nanos.Load()).UTC() }
func (c *resetClock) add(d time.Duration) { c.nanos.Add(int64(d)) }

type resetFixture struct {
	a                                      *adapter
	acct                                   contract.UpstreamAccount
	state                                  *resetState
	clock                                  *resetClock
	mu                                     sync.Mutex
	reads, lists, consumes                 int
	usage, credits, answer                 string
	usageStatus, listStatus, consumeStatus int
	usageAt                                func(int) (int, string)
	consumeAt                              func(int, map[string]string) (int, string)
	bodies                                 []map[string]string
}

func resetUsage(used float64, span time.Duration, at time.Time, count string) string {
	return fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":%g,"limit_window_seconds":%d,"reset_at":%d}},"rate_limit_reset_credits":{"available_count":%s}}`, used, int64(span/time.Second), at.Unix(), count)
}

func resetCredits(until time.Time) string {
	return fmt.Sprintf(`{"credits":[{"id":"soon","status":"available","expires_at":%q}]}`, until.Format(time.RFC3339))
}

func newResetFixture(t *testing.T) *resetFixture {
	t.Helper()
	f := &resetFixture{clock: &resetClock{}, state: newResetState(), usageStatus: 200, listStatus: 200, consumeStatus: 200, answer: `{"code":"reset","windows_reset":2}`}
	f.clock.nanos.Store(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC).UnixNano())
	f.state.now = f.clock.now
	dir := t.TempDir()
	f.state.dirs = func() []string { return []string{dir} }
	f.usage = resetUsage(100, resetWeek, f.clock.now().Add(3*24*time.Hour), "2")
	f.credits = resetCredits(f.clock.now().Add(20 * time.Minute))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, want := range map[string]string{"Accept": "application/json", "chatgpt-account-id": "account-test", "originator": "codex_cli_rs"} {
			if r.Header.Get(key) != want {
				t.Errorf("header %s missing", key)
			}
		}
		if r.UserAgent() == "" || r.Header.Get("version") != "" {
			t.Error("request identity")
		}
		auth := r.Header.Get("Authorization")
		if auth != "Bearer access-marker" && auth != "Bearer new-access-marker" {
			t.Error("authentication")
		}
		f.mu.Lock()
		var status int
		var body string
		switch r.URL.Path {
		case "/api/wham/usage":
			if r.Method != "GET" {
				t.Error("usage method")
			}
			f.reads++
			status, body = f.usageStatus, f.usage
			if f.usageAt != nil {
				status, body = f.usageAt(f.reads)
			}
		case "/api/wham/rate-limit-reset-credits":
			if r.Method != "GET" {
				t.Error("list method")
			}
			f.lists++
			status, body = f.listStatus, f.credits
		case "/api/wham/rate-limit-reset-credits/consume":
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("consume method/content type")
			}
			var b map[string]string
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				t.Error("consume JSON")
			}
			if len(b) != 2 {
				t.Error("consume fields")
			}
			f.bodies = append(f.bodies, b)
			f.consumes++
			status, body = f.consumeStatus, f.answer
			if f.consumeAt != nil {
				status, body = f.consumeAt(f.consumes, b)
			}
		default:
			t.Error("unexpected path", r.URL.Path)
			status = 404
		}
		f.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	f.a, f.acct = newTestAdapter(t, s, &fakeTokens{})
	f.a.resets = f.state
	f.acct.Settings = settings{BaseURL: s.URL + "/api/codex", AutoReset: "both"}
	return f
}

func (f *resetFixture) restore(t *testing.T, cause contract.RestoreCause) contract.RestoreResult {
	t.Helper()
	out, err := f.a.RestoreQuota(t.Context(), f.acct, cause)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestResetSettingsAndCause(t *testing.T) {
	a := &adapter{}
	for _, mode := range []string{"week", "expiring", "both"} {
		for _, base := range []string{"", `,"base_url":"http://localhost/api/codex/"`} {
			s, err := a.ParseAccount([]byte(`{"auto_reset":"` + mode + `"` + base + `}`))
			if err != nil || s.(settings).AutoReset != mode {
				t.Fatal(s, err)
			}
			want := time.Duration(0)
			if mode != "week" {
				want = 5 * time.Minute
			}
			if a.RestoreInterval(contract.UpstreamAccount{Settings: s}) != want {
				t.Fatal("interval", mode)
			}
		}
	}
	for _, raw := range []string{`null`, `false`, `3`, `[]`, `{}`, `""`, `"Week"`, `"both "`, `"off"`} {
		if _, err := a.ParseAccount([]byte(`{"auto_reset":` + raw + `}`)); err == nil {
			t.Fatal("accepted", raw)
		}
	}
	if _, err := a.ParseAccount([]byte(`{"auto_reset":"both","base_url":"https://example.invalid"}`)); err == nil {
		t.Fatal("accepted non codex base")
	}
	for _, mode := range []string{"", "week", "expiring", "both"} {
		for _, cause := range []contract.RestoreCause{contract.RestoreNoCandidate, contract.RestoreScheduled, 99} {
			f := newResetFixture(t)
			s := f.acct.Settings.(settings)
			s.AutoReset = mode
			f.acct.Settings = s
			f.restore(t, cause)
			allowed := cause == contract.RestoreNoCandidate && (mode == "week" || mode == "both") || cause == contract.RestoreScheduled && (mode == "expiring" || mode == "both")
			if (f.reads > 0) != allowed {
				t.Fatalf("mode %q cause %v read %d", mode, cause, f.reads)
			}
		}
	}
	if a.RestoreInterval(contract.UpstreamAccount{}) != 0 {
		t.Fatal("invalid settings")
	}
	if out, err := a.RestoreQuota(t.Context(), contract.UpstreamAccount{}, contract.RestoreScheduled); err != nil || out.Restored {
		t.Fatal(out, err)
	}
}

func TestResetWeekEligibilityAndThrottle(t *testing.T) {
	for _, tc := range []struct {
		name        string
		used        float64
		span, reset time.Duration
		count       string
		spend       bool
		next        time.Duration
	}{
		{"week", 100, resetWeek, 72 * time.Hour, "2", true, 10 * time.Minute},
		{"day", 101, 24 * time.Hour, time.Hour, "1", true, 10 * time.Minute},
		{"short", 100, 23 * time.Hour, time.Hour, "2", false, time.Minute},
		{"five hours", 100, 5 * time.Hour, time.Hour, "2", false, time.Minute},
		{"not full", 99.9, resetWeek, time.Hour, "2", false, time.Minute},
		{"past", 100, resetWeek, -time.Second, "2", false, time.Minute},
		{"zero count", 100, resetWeek, time.Hour, "0", false, 10 * time.Minute},
		{"null count", 100, resetWeek, time.Hour, "null", false, 10 * time.Minute},
		{"negative count", 100, resetWeek, time.Hour, "-1", false, 10 * time.Minute},
		{"fraction count", 100, resetWeek, time.Hour, "1.5", false, 10 * time.Minute},
		{"string count", 100, resetWeek, time.Hour, `"1"`, false, 10 * time.Minute},
		{"object count", 100, resetWeek, time.Hour, `{}`, false, 10 * time.Minute},
		{"large count", 100, resetWeek, time.Hour, "9999999999999999999999999", false, 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			now := f.clock.now()
			f.usage = resetUsage(tc.used, tc.span, now.Add(tc.reset), tc.count)
			out := f.restore(t, contract.RestoreNoCandidate)
			if out.Restored != tc.spend || (f.consumes == 1) != tc.spend {
				t.Fatal(out, f.consumes)
			}
			if !f.state.weekNext["a"].Equal(now.Add(tc.next)) {
				t.Fatal("next", f.state.weekNext["a"])
			}
			n := f.reads
			f.clock.add(tc.next - time.Second)
			f.restore(t, contract.RestoreNoCandidate)
			if f.reads != n {
				t.Fatal("not throttled")
			}
		})
	}
}

func TestResetReadingValidation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		fail       bool
	}{
		{"no windows", `{}`, 200, false},
		{"null windows", `{"rate_limit":{"primary_window":null}}`, 200, false},
		{"placeholder", `{"rate_limit":{"primary_window":{"used_percent":0}}}`, 200, false},
		{"missing count", `{"rate_limit":{"primary_window":{"used_percent":100,"limit_window_seconds":604800,"reset_after_seconds":200000}}}`, 200, false},
		{"null", `null`, 200, true},
		{"array", `[]`, 200, true},
		{"broken", `{`, 200, true},
		{"trailing", `{} {}`, 200, true},
		{"invalid given window", `{"rate_limit":{"primary_window":{"used_percent":100}}}`, 200, true},
		{"invalid rate", `{"rate_limit":false}`, 200, true},
		{"HTTP", `{}`, 503, true},
		{"oversize", strings.Repeat(" ", 1<<20) + `{}`, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			f.usage, f.usageStatus = tc.body, tc.status
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
			if (err != nil) != tc.fail || out.Restored || f.consumes != 0 {
				t.Fatal(out, err)
			}
			want := time.Minute
			if tc.fail || tc.name == "missing count" {
				want = 10 * time.Minute
			}
			if !f.state.weekNext["a"].Equal(f.clock.now().Add(want)) {
				t.Fatal("next")
			}
			if tc.name == "no windows" || tc.name == "null windows" || tc.name == "placeholder" {
				if _, err := quotaBody([]byte(tc.body), f.clock.now()); err == nil {
					t.Fatal("QueryQuota empty-window contract changed")
				}
			}
		})
	}
}

func TestResetWeekRecordRechecksAndExpires(t *testing.T) {
	for _, tc := range []struct {
		name     string
		used     float64
		span     time.Duration
		reset    time.Time
		restored bool
		next     time.Duration
	}{
		{"free", 30, resetWeek, time.Time{}, true, time.Minute},
		{"no blocked windows", 100, resetWeek, time.Unix(1, 0), true, time.Minute},
		{"weekly blocked", 100, resetWeek, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), false, 10 * time.Minute},
		{"short blocked", 100, 5 * time.Hour, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), false, time.Minute},
		{"unknown blocked", 100, resetWeek, time.Time{}, false, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			now := f.clock.now()
			f.state.spent["a"] = resetSpent{Until: now.Add(time.Hour), At: now.Add(-time.Hour), Result: contract.RestoreResult{Restored: true}}
			f.usage = resetUsage(tc.used, tc.span, tc.reset, "2")
			out := f.restore(t, contract.RestoreNoCandidate)
			if out.Restored != tc.restored || f.consumes != 0 || (out.Quota != nil) != tc.restored {
				t.Fatal(out, f.consumes)
			}
			if !f.state.weekNext["a"].Equal(now.Add(tc.next)) {
				t.Fatal("next")
			}
			f.clock.add(2 * time.Hour)
			f.usage = resetUsage(100, resetWeek, f.clock.now().Add(48*time.Hour), "1")
			if !f.restore(t, contract.RestoreNoCandidate).Restored || f.consumes != 1 {
				t.Fatal("did not use after old week expired")
			}
		})
	}
}

func TestResetConcurrentWeekReturnsSameResult(t *testing.T) {
	f := newResetFixture(t)

	var starts atomic.Int32
	started := make(chan struct{}, 2)
	f.state.now = func() time.Time {
		now := f.clock.now()
		if starts.Add(1) <= 2 {
			started <- struct{}{}
		}
		return now
	}
	f.state.mu.Lock()
	results := make(chan contract.RestoreResult, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			out, err := f.a.RestoreQuota(context.Background(), f.acct, contract.RestoreNoCandidate)
			results <- out
			errs <- err
		}()
	}
	<-started
	<-started
	f.clock.add(time.Second)
	f.state.mu.Unlock()
	o1, o2 := <-results, <-results
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if !o1.Restored || !reflect.DeepEqual(o1, o2) || f.consumes != 1 {
		t.Fatal(o1, o2, f.consumes)
	}

	f.clock.add(11 * time.Minute)
	f.restore(t, contract.RestoreNoCandidate)
	if f.consumes != 1 {
		t.Fatal("second weekly card")
	}
}

func TestResetCreditSelectionAndConsumeFailures(t *testing.T) {
	for _, tc := range []struct {
		name, list, answer        string
		listStatus, consumeStatus int
		credit                    string
		fail, restored            bool
	}{
		{"earliest", `{"credits":[{"id":"never","status":"available"},{"id":"late","status":"available","expires_at":"2027-01-01T00:00:00Z"},{"id":"used","status":"redeemed","expires_at":"2026-01-01T00:00:00Z"},{"id":"soon","status":"available","expires_at":"2026-12-01T00:00:00Z"}]}`, `{"code":"reset","windows_reset":2}`, 200, 200, "soon", false, true},
		{"invalid expiry", `{"credits":[{"id":"first","status":"available","expires_at":4},{"id":"second","status":"available","expires_at":"bad"}]}`, `{"code":"reset"}`, 200, 200, "first", false, true},
		{"no credit", `{"credits":[{"id":"","status":"available"},{"id":"used","status":"redeemed"}]}`, `{}`, 200, 200, "", false, false},
		{"list HTTP", `{}`, `{}`, 500, 200, "", true, false},
		{"list JSON", `no`, `{}`, 200, 200, "", true, false},
		{"list null", `null`, `{}`, 200, 200, "", true, false},
		{"list shape", `{"credits":true}`, `{}`, 200, 200, "", true, false},
		{"consume HTTP", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":"reset"}`, 200, 500, "x", true, false},
		{"consume JSON", `{"credits":[{"id":"x","status":"available"}]}`, `oops`, 200, 200, "x", true, false},
		{"no code", `{"credits":[{"id":"x","status":"available"}]}`, `{"windows_reset":1}`, 200, 200, "x", true, false},
		{"empty code", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":""}`, 200, 200, "x", true, false},
		{"null code", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":null}`, 200, 200, "x", true, false},
		{"wrong code type", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":1}`, 200, 200, "x", true, false},
		{"nothing", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":"nothing_to_reset"}`, 200, 200, "x", false, false},
		{"no_credit", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":"no_credit"}`, 200, 200, "x", false, false},
		{"redeemed", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":"already_redeemed"}`, 200, 200, "x", false, false},
		{"unknown", `{"credits":[{"id":"x","status":"available"}]}`, `{"code":"surprise"}`, 200, 200, "x", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			f.credits, f.answer, f.listStatus, f.consumeStatus = tc.list, tc.answer, tc.listStatus, tc.consumeStatus
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
			if (err != nil) != tc.fail || out.Restored != tc.restored {
				t.Fatal(out, err)
			}
			if tc.credit == "" && f.consumes != 0 || tc.credit != "" && (f.consumes != 1 || f.bodies[0]["credit_id"] != tc.credit) {
				t.Fatal("selection/consume count")
			}
			if f.state.attempts.Load() != 1 {
				t.Fatal("attempt not counted")
			}
			if out.Restored && (out.Quota == nil || !out.Quota.Complete || len(out.Quota.Windows) != 1) {
				t.Fatal("missing full read")
			}
		})
	}
}

func TestReset401RecoveryAndUUID(t *testing.T) {
	validUUID := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, again := range []bool{false, true} {
		f := newResetFixture(t)
		f.consumeAt = func(n int, _ map[string]string) (int, string) {
			if n == 1 || again {
				return 401, `{}`
			}
			return 200, `{"code":"reset"}`
		}
		out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
		if (err != nil) != again || out.Restored == again || f.consumes != 2 {
			t.Fatal(out, err, f.consumes)
		}
		if !validUUID.MatchString(f.bodies[0]["redeem_request_id"]) || f.bodies[0]["redeem_request_id"] != f.bodies[1]["redeem_request_id"] {
			t.Fatal("UUIDv4 not reused")
		}
		if f.a.tokens.(*fakeTokens).recovers != 1 {
			t.Fatal("recovery count")
		}
	}

	for _, path := range []string{"usage", "list"} {
		f := newResetFixture(t)
		if path == "usage" {
			f.usageAt = func(n int) (int, string) {
				if n == 1 {
					return 401, `{}`
				}
				return 200, f.usage
			}
		} else {
			f.listStatus = 401
		}
		_, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
		if path == "usage" && err != nil || path == "list" && (err == nil || f.lists != 2 || f.consumes != 0) {
			t.Fatal(path, err)
		}
		if f.a.tokens.(*fakeTokens).recovers != 1 {
			t.Fatal("GET recovery")
		}
	}
}

type resetTransportFunc func(*http.Request) (*http.Response, error)

func (f resetTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestResetNetworkAndTokenFailures(t *testing.T) {
	for _, kind := range []string{"get", "recover", "network", "consume network", "read body"} {
		t.Run(kind, func(t *testing.T) {
			f := newResetFixture(t)
			tokens := f.a.tokens.(*fakeTokens)
			switch kind {
			case "get":
				tokens.getErr = errors.New("access-marker refresh-marker")
			case "recover":
				f.usageStatus = 401
				tokens.recoverErr = errors.New("refresh-marker")
			case "network":
				f.a.resetClient.Transport = resetTransportFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("access-marker") })
			case "consume network", "read body":
				base := f.a.resetClient.Transport
				f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/consume") {
						if kind == "read body" {
							return &http.Response{StatusCode: 200, Header: http.Header{}, Body: resetBadBody{}}, nil
						}
						return nil, errors.New("access-marker")
					}
					return base.RoundTrip(r)
				})
			}
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
			if err == nil || out.Restored || strings.Contains(err.Error(), "marker") {
				t.Fatal(out, err)
			}
			if f.consumes > 0 || tokens.recovers > 1 {
				t.Fatal("retried")
			}
		})
	}
}

type resetBadBody struct{}

func (resetBadBody) Read([]byte) (int, error) { return 0, errors.New("access-marker") }
func (resetBadBody) Close() error             { return nil }

func TestResetRereadFailureStillRestored(t *testing.T) {
	f := newResetFixture(t)
	f.usageAt = func(n int) (int, string) {
		if n > 1 {
			return 502, `access-marker`
		}
		return 200, f.usage
	}
	out := f.restore(t, contract.RestoreNoCandidate)
	if !out.Restored || out.Quota != nil || len(f.state.spent) != 1 || f.state.rereadFailures.Load() != 1 {
		t.Fatal(out)
	}
}

func TestResetEffectiveProxy(t *testing.T) {
	f := newResetFixture(t)
	base := f.acct.Settings.(settings).BaseURL
	f.acct.Proxy = strings.TrimSuffix(base, "/api/codex")
	f.acct.Settings = settings{BaseURL: "http://upstream.invalid/api/codex", AutoReset: "week"}
	if !f.restore(t, contract.RestoreNoCandidate).Restored || f.consumes != 1 {
		t.Fatal("proxy not used")
	}
}

func TestResetLogsAndRecordsDoNotLeak(t *testing.T) {
	for _, kind := range []string{"success", "code echoes token", "code echoes request id", "HTTP echoes secrets", "reread fails"} {
		t.Run(kind, func(t *testing.T) {
			f := newResetFixture(t)
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })
			switch kind {
			case "code echoes token":
				f.answer = `{"code":"access-marker refresh-marker id-marker"}`
			case "code echoes request id":
				f.consumeAt = func(_ int, b map[string]string) (int, string) {
					s, _ := json.Marshal(map[string]string{"code": b["redeem_request_id"]})
					return 200, string(s)
				}
			case "HTTP echoes secrets":
				f.consumeStatus = 500
				f.answer = `access-marker refresh-marker`
			case "reread fails":
				f.usageAt = func(n int) (int, string) {
					if n > 1 {
						return 200, `{"rate_limit":{"primary_window":{"used_percent":"refresh-marker"}}}`
					}
					return 200, f.usage
				}
			}
			_, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
			all := logs.String()
			if err != nil {
				all += err.Error()
			}
			for _, dir := range f.state.dirs() {
				for _, name := range []string{resetAutouseFile, resetHistoryFile} {
					b, e := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec
					if e != nil && !errors.Is(e, os.ErrNotExist) {
						t.Fatal(e)
					}
					all += string(b)
				}
			}
			secrets := []string{"access-marker", "refresh-marker", "id-marker", "seed-marker", "redeem_request_id"}
			for _, b := range f.bodies {
				secrets = append(secrets, b["redeem_request_id"])
			}
			for _, s := range secrets {
				if strings.Contains(all, s) {
					t.Fatal("secret in output")
				}
			}
			if !strings.Contains(logs.String(), `"account_id":"a"`) || !strings.Contains(logs.String(), `"reason":"week"`) || !strings.Contains(logs.String(), `"count":1`) {
				t.Fatal("missing use log fields")
			}
			level := `"level":"WARN"`
			if kind == "success" || kind == "reread fails" {
				level = `"level":"INFO"`
			}
			if !strings.Contains(logs.String(), level) {
				t.Fatal("missing level")
			}
		})
	}
}

func TestResetRequestsNeverReuseConnectionsOrFollowRedirects(t *testing.T) {
	for _, redirect := range []bool{false, true} {
		seen := map[string]bool{}
		calls, consumes := 0, 0
		var endpoint string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if seen[r.RemoteAddr] {
				t.Error("reset request reused a connection that could be implicitly retried")
			}
			seen[r.RemoteAddr] = true
			if strings.HasSuffix(r.URL.Path, "/consume") {
				consumes++
				if redirect {
					w.Header().Set("Location", endpoint+"/wham/rate-limit-reset-credits/consume")
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				}
				_, _ = io.WriteString(w, `{"code":"reset"}`)
			} else if strings.HasSuffix(r.URL.Path, "/usage") {
				_, _ = io.WriteString(w, resetUsage(100, resetWeek, time.Now().Add(time.Hour), "1"))
			} else {
				_, _ = io.WriteString(w, `{"credits":[{"id":"x","status":"available"}]}`)
			}
		}))
		endpoint = s.URL
		a, acct := newTestAdapter(t, s, &fakeTokens{})
		a.resets = newResetState()
		a.resets.dirs = func() []string { return nil }
		acct.Settings = settings{BaseURL: s.URL + "/codex", AutoReset: "week"}
		out, err := a.RestoreQuota(t.Context(), acct, contract.RestoreNoCandidate)
		s.Close()
		wantCalls := 4
		if redirect {
			wantCalls = 3
		}
		if calls != wantCalls || consumes != 1 || (err != nil) != redirect || out.Restored == redirect {
			t.Fatal(calls, consumes, out, err)
		}
	}
}

func TestResetReadingUsesReceiptTime(t *testing.T) {
	f := newResetFixture(t)
	f.usageAt = func(int) (int, string) {
		f.clock.add(2 * time.Minute)
		return 200, `{"rate_limit":{"primary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_after_seconds":3600}}}`
	}
	reading, err := f.a.resetRead(t.Context(), f.acct)
	if err != nil || !reading.quota.ObservedAt.Equal(f.clock.now()) || !reading.quota.Windows[0].Resets.Equal(f.clock.now().Add(time.Hour)) {
		t.Fatal(reading, err)
	}

	f.usage = resetUsage(100, resetWeek, f.clock.now().Add(time.Minute), "1")
	f.usageAt = func(int) (int, string) { f.clock.add(2 * time.Minute); return 200, f.usage }
	if f.restore(t, contract.RestoreNoCandidate).Restored || f.consumes != 0 {
		t.Fatal("spent on a window that expired during reading")
	}
}
