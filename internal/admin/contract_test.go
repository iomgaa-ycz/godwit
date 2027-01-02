package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

type contractBackend struct {
	backend
	fixture string
}

func (b *contractBackend) AdminAccounts(now time.Time) []engine.AdminAccount {
	if b.fixture == "empty" {
		return []engine.AdminAccount{}
	}
	out := b.backend.AdminAccounts(now)
	if b.fixture == "active" {
		out[0].CooldownUntil = time.Unix(1, 0)
		out[0].CredentialLocked = true
		out[0].Callable = false
		out[0].ModelCooldowns = map[string]time.Time{"m": time.Unix(1, 0)}
		out[0].Breaker = &breaker.Status{State: breaker.Open, Until: time.Unix(1, 0), Consecutive: 2, Samples: 3, Failures: 2, Health: 0.5}
		out[0].Admission = admission.Status{InFlight: 2, Queued: 1}
	}
	if name, ok := strings.CutPrefix(b.fixture, "state_"); ok {
		applyState(&out[0], name)
	}
	if b.fixture == "discovery" || b.fixture == "discovery_file" {
		out[0].Models = []string{"m", "auto-1"}
		out[0].ConfiguredModels = []string{"m"}
		out[0].AutoModels = true
		out[0].ExcludeModels = []string{"re:^x-.*$"}
		out[0].Discovery = &account.DiscoveryStatus{Models: []string{"auto-1", "auto-2"}, FetchedAt: time.Unix(2, 0), AttemptedAt: time.Unix(3, 0), LastError: "http_status", LastErrorStatus: 502}
	}
	return out
}

type fakeRefresher struct {
	outcome engine.RefreshOutcome
	err     error
}

func (f *fakeRefresher) Refresh(context.Context, string) (engine.RefreshOutcome, error) {
	return f.outcome, f.err
}

func refreshFixture(t *testing.T, name string) *fakeRefresher {
	t.Helper()
	list := &account.DiscoveryStatus{Models: []string{"auto-1", "auto-2"}, FetchedAt: time.Unix(2, 0), AttemptedAt: time.Unix(3, 0)}
	switch name {
	case "refresh_success", "refresh_joined", "refresh_cross_origin", "refresh_remote_disabled", "refresh_banned":
		return &fakeRefresher{outcome: engine.RefreshOutcome{Result: "succeeded", Discovery: list}}
	case "refresh_failed":
		return &fakeRefresher{outcome: engine.RefreshOutcome{Result: "failed", Discovery: &account.DiscoveryStatus{AttemptedAt: time.Unix(3, 0), LastError: "http_status", LastErrorStatus: 502}}}
	case "refresh_account_not_found":
		return &fakeRefresher{err: account.ErrUnknownAccount}
	case "refresh_template_account":
		return &fakeRefresher{err: account.ErrTemplateAccount}
	case "refresh_discovery_unsupported":
		return &fakeRefresher{err: engine.ErrDiscoveryUnsupported}
	case "refresh_discovery_in_progress":
		return &fakeRefresher{err: engine.ErrDiscoveryInProgress}
	case "refresh_discovery_unavailable":
		return &fakeRefresher{err: engine.ErrDiscoveryUnavailable}
	case "refresh_generation_changed":
		return &fakeRefresher{outcome: engine.RefreshOutcome{Discarded: engine.DiscoveryDiscardedIdentityMoved}}
	case "refresh_account_gone":
		return &fakeRefresher{outcome: engine.RefreshOutcome{Discarded: engine.DiscoveryDiscardedAccountGone}}
	case "refresh_shutting_down":
		return &fakeRefresher{outcome: engine.RefreshOutcome{Discarded: engine.DiscoveryDiscardedShuttingDown}}
	case "refresh_internal_error":
		return &fakeRefresher{err: errors.New("fixture refresh failure")}
	}
	t.Fatalf("unknown refresh fixture %q", name)
	return nil
}

func (b *contractBackend) AdminAccount(id string, now time.Time) (engine.AdminAccount, error) {
	if b.fixture == "empty" {
		return engine.AdminAccount{}, account.ErrUnknownAccount
	}
	return b.backend.AdminAccount(id, now)
}

func (b *contractBackend) AdminCounters() map[hook.Key]uint64 {
	if b.fixture == "panic" {
		panic("fixture backend failure")
	}
	if b.fixture == "empty" {
		return map[hook.Key]uint64{}
	}
	return b.backend.AdminCounters()
}

func (b *contractBackend) ClearCooldown(id string) (account.ClearedCooldown, *breaker.Status, error) {
	if b.fixture == "panic" {
		panic("fixture backend failure")
	}
	if b.fixture == "empty" {
		return account.ClearedCooldown{}, nil, nil
	}
	return b.backend.ClearCooldown(id)
}

var brokenAccounts = map[string]breaker.Status{
	"breaker_open":      {State: breaker.Open, Until: stateFixtureNow, Consecutive: 5, Health: 0.41},
	"breaker_half_open": {State: breaker.HalfOpen, Consecutive: 5, Health: 0.2},
	"breaker_closed":    {State: breaker.Closed, Consecutive: 2, Samples: 8, Failures: 3, Health: 0.7},
}

func (b *contractBackend) ResetBreaker(id string) (reset bool, current *breaker.Status, err error) {
	if b.fixture == "panic" {
		panic("fixture backend failure")
	}
	if status, ok := brokenAccounts[b.fixture]; ok {
		return status.State == breaker.Open, &status, nil
	}
	return b.backend.ResetBreaker(id)
}

func (b *contractBackend) Restore(id string) (engine.ManualResult, error) {
	if b.fixture == "panic" {
		panic("fixture restorer failure")
	}
	if strings.HasPrefix(b.fixture, "restore_") && b.err == nil {
		return engine.ManualResult{Result: strings.TrimPrefix(b.fixture, "restore_")}, nil
	}
	return b.backend.Restore(id)
}

var stateFixtureNow = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

func applyState(a *engine.AdminAccount, name string) {
	now := stateFixtureNow
	window := func(used float64, resets time.Time) *contract.QuotaRecord {
		return &contract.QuotaRecord{ObservedAt: now, Windows: []contract.QuotaWindow{{Name: "5h", Used: used, Resets: resets, Span: 5 * time.Hour}}}
	}
	cooling := func(reason string) {
		a.CooldownUntil, a.CooldownReason, a.Callable = now.Add(30*time.Minute), reason, false
	}
	switch name {
	case "balance_exhausted":
		a.Quota = &contract.QuotaRecord{ObservedAt: now, Balances: []contract.QuotaBalance{{Currency: "CNY", Total: "0", Granted: "0", ToppedUp: "0"}}}
	case "quota_window":
		a.Quota = window(100, now.Add(2*time.Hour))
	case "quota_cooling":
		a.CooldownUntil, a.CooldownReason, a.Callable = now.Add(time.Hour), "quota", false
	case "breaker_open":
		a.Breaker, a.Callable = &breaker.Status{State: breaker.Open, Until: now.Add(10 * time.Minute), Consecutive: 5, Samples: 5, Failures: 5}, false
	case "breaker_expired":
		a.Breaker, a.Callable = &breaker.Status{State: breaker.Open, Until: now.Add(-10 * time.Minute), Consecutive: 5, Samples: 5, Failures: 5}, true
	case "half_open":
		a.Breaker, a.Callable = &breaker.Status{State: breaker.HalfOpen, Samples: 5, Failures: 5, Health: 0.2}, false
	case "cooling_rate_limit":
		cooling("rate_limit")
	case "cooling_source_dead":
		cooling("source_dead")
	case "cooling_translation":
		cooling("translation")
	case "cooling_model_unserved":
		cooling("model_unserved")
	case "cooling_other":
		cooling("test-only-new-reason")
	case "low_balance":
		a.Adapter = "openai-compat"
		a.Settings = json.RawMessage(`{"base_url":"https://api.deepseek.com/v1","plan":"deepseek"}`)
		a.Quota = &contract.QuotaRecord{ObservedAt: now, Balances: []contract.QuotaBalance{{Currency: "CNY", Total: "99.00", Granted: "0", ToppedUp: "99.00"}}}
	case "quota_tight":
		a.Quota = window(85, now.Add(time.Hour))
	}
}

func fixedClockFixture(name string) bool {
	return strings.HasPrefix(name, "state_") || slices.Contains([]string{"normal", "active", "empty", "balances", "no_quota", "discovery", "discovery_file", "cookie"}, name)
}

var reloadReasons = map[string]string{
	"reload_invalid": "invalid configuration", "reload_invalid-stored-project": engine.ReasonProjectConflict, "reload_invalid-stored-key": reasonKeyConflict,
}

func sharedFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	if strings.HasPrefix(name, "login_") {
		return sharedLoginFixture(t, name)
	}
	if strings.HasPrefix(name, "write_") {
		parts := strings.SplitN(strings.TrimPrefix(name, "write_"), "_", 2)
		h, key, _ := accountWriteFixture(t, parts[0], parts[1])
		return h, key
	}
	if strings.HasPrefix(name, "calls_") {
		return callsFixture(t, name)
	}
	if strings.HasPrefix(name, "pricing") {
		return pricingFixture(t, name)
	}
	if strings.HasPrefix(name, "events_") {
		return eventsFixture(t, name)
	}
	if strings.HasPrefix(name, "live_") {
		return liveFixture(t, name)
	}
	if isTeamFixture(name) {
		return teamFixture(t, name)
	}
	if strings.HasPrefix(name, "gateway_") {
		return gatewayFixture(t, name)
	}
	if strings.HasPrefix(name, "detail_") {
		h, key, _ := detailFixture(t, name)
		h.backend = &contractBackend{backend: *h.backend.(*backend), fixture: "normal"}
		h.now = func() time.Time { return stateFixtureNow }
		if name == "detail_current" {
			h.team.SourceTags = worldTags{"a": {"standard", "eu"}}
		}
		return h, key
	}
	h, key, _ := adminFixture(t, false)
	h.remote = strings.HasSuffix(name, "insecure_transport")
	if name == "uninitialized" || strings.HasPrefix(name, "uninitialized_") {
		h.store, key = store.OpenMemory(), ""
		h.store.SetBootstrapTokenForTest(fixtureBootstrapToken, h.now().Add(time.Hour))
		if name == "uninitialized_banned" {
			h.loopback.bannedUntil = h.now().Add(time.Hour)
		}
		return h, key
	}
	switch name {
	case "must_change_password":
		return h, mustChangeToken(t, h.store)
	case "no_token_perm":
		return h, issueToken(t, h.store, fixtureUser(t, h).ID, []string{"gateway.read"}, nil, h.now())
	case "my_tokens":
		if _, _, err := h.store.CreateToken(fixtureUser(t, h).ID, "ci-token", []string{"auth.manage_own_tokens", "gateway.read"}, nil, store.AuditActor{}, h.now()); err != nil {
			t.Fatal(err)
		}
		return h, key
	}
	if fixedClockFixture(name) {
		h.now = func() time.Time { return stateFixtureNow }
	}
	if name == "active" {
		h.team.SourceTags = worldTags{"a": {"standard", "eu"}}
	}
	b := &contractBackend{fixture: name}
	b.quota = &contract.QuotaRecord{ObservedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600)), Windows: []contract.QuotaWindow{{Name: "week", Used: 5}, {Name: "day", Used: 10, Resets: time.Unix(1, 0), Span: time.Hour}}}
	errorsByName := map[string]error{
		"account_not_found": account.ErrUnknownAccount, "template_account": account.ErrTemplateAccount,
		"generation_changed": account.ErrStaleAccount, "restore_unsupported": engine.ErrRestoreUnsupported,
		"restore_in_progress": engine.ErrRestoreInProgress, "restore_unavailable": engine.ErrRestoreUnavailable,
	}
	b.err = errorsByName[name]
	switch name {
	case "normal", "cookie", "insecure_transport", "active", "empty", "cross_origin", "remote_disabled", "method_not_allowed", "not_found", "unauthorized", "discovery", "discovery_file", "breaker_open", "breaker_half_open", "breaker_closed":
	case "internal_error":
		h.now = func() time.Time { panic("fixture clock failure") }
	case "balances":
		b.quota.Balances = []contract.QuotaBalance{{Currency: "USD", Total: "001.2300", Granted: "0", ToppedUp: "1.2300"}, {Currency: "CNY", Total: "2.50", Granted: "0.50", ToppedUp: "2.00"}}
	case "no_quota":
		b.quota = nil
	case "panic":
		b.panicRead = true
	case "banned":
		h.loopback.bannedUntil = h.now().Add(time.Hour)
	default:
		if b.err == nil && !strings.HasPrefix(name, "state_") && !strings.HasPrefix(name, "refresh_") && !slices.Contains([]string{"restore_not_restored", "restore_discarded", "restore_uncertain", "restore_adapter_error", "restore_panic", "restore_timeout", "reload_applied", "reload_skipped", "reload_invalid", "reload_refused", "reload_failed", "reload_invalid-stored-project", "reload_invalid-stored-key", "reload_unavailable", "reload_timeout", "reload_mixed-skipped", "reload_mixed-invalid", "reload_applied-watch-errors", "reload_skipped-watch-errors", "watch_errors"}, name) {
			t.Fatalf("unknown shared fixture %q", name)
		}
	}
	h.backend, h.manual = b, b
	if strings.HasPrefix(name, "refresh_") {
		h.writes = WriteConfig{Discovery: refreshFixture(t, name)}
	}
	if name == "refresh_banned" {
		h.loopback.bannedUntil = h.now().Add(time.Hour)
	}
	if name == "discovery_file" {
		h.writes = WriteConfig{DiscoveryDir: true}
	}
	h.watcher = reloadFunc(func(ctx context.Context) (watcher.ReloadResult, error) {
		switch name {
		case "panic":
			panic("fixture watcher failure")
		case "reload_unavailable":
			return watcher.ReloadResult{}, watcher.ErrReloadUnavailable
		case "reload_timeout":
			<-ctx.Done()
			return watcher.ReloadResult{}, ctx.Err()
		}
		result := watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}
		if name == "watch_errors" || name == "reload_applied-watch-errors" || name == "reload_skipped-watch-errors" {
			result.WatchErrors = []string{"accounts"}
		}
		if slices.Contains([]string{"reload_mixed-skipped", "reload_mixed-invalid", "reload_applied-watch-errors"}, name) {
			result.Results = []watcher.SourceResult{{Source: "0.yaml", Result: "applied"}}
			switch name {
			case "reload_mixed-skipped":
				result.Results = append(result.Results, watcher.SourceResult{Source: "1.yaml", Result: "skipped"})
			case "reload_mixed-invalid":
				reason := "invalid configuration"
				result.Results = append(result.Results, watcher.SourceResult{Source: "1.yaml", Result: "invalid", Reason: &reason})
			}
			return result, nil
		}
		if name == "reload_skipped-watch-errors" {
			result.Results = []watcher.SourceResult{{Source: "config.yaml", Result: "skipped"}}
			return result, nil
		}
		if outcome, ok := strings.CutPrefix(name, "reload_"); ok {
			outcome, _, _ = strings.Cut(outcome, "-")
			var reason *string
			if text, ok := reloadReasons[name]; ok {
				reason = &text
			}
			result.Results = []watcher.SourceResult{{Source: "config.yaml", Result: outcome, Reason: reason}}
		}
		return result, nil
	})
	return h, key
}

func contractDocument(t *testing.T) map[string]any {
	t.Helper()
	b, err := admincontract.Files.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func casePattern(t *testing.T, doc map[string]any, request admintest.Request) string {
	t.Helper()
	pattern, ok := admintest.Resolve(slices.Collect(maps.Keys(doc["paths"].(map[string]any))), request.Path)
	if !ok {
		t.Fatalf("no contract route for %s", request.Path)
	}
	return pattern
}

func responseSchema(t *testing.T, doc map[string]any, c admintest.Case) *jsonschema.Schema {
	t.Helper()
	paths := doc["paths"].(map[string]any)
	op := paths[casePattern(t, doc, c.Request)].(map[string]any)[strings.ToLower(c.Request.Method)].(map[string]any)
	response, ok := op["responses"].(map[string]any)[strconv.Itoa(c.Expect.Status)].(map[string]any)
	if !ok {
		t.Fatalf("%s missing response status", c.ID)
	}
	components := doc["components"].(map[string]any)
	if ref, ok := response["$ref"].(string); ok {
		response = components["responses"].(map[string]any)[strings.TrimPrefix(ref, "#/components/responses/")].(map[string]any)
	}
	schema := response["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource("urn:godwit:admin", map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "components": components, "allOf": []any{schema}}); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile("urn:godwit:admin")
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func sharedCases(t *testing.T) []admintest.Case {
	t.Helper()
	cases, err := admintest.Cases()
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no shared cases")
	}
	return cases
}

func jsonPointer(t *testing.T, v any, pointer string) any {
	t.Helper()
	if pointer == "" {
		return v
	}
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch item := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = item[part]
			if !ok {
				t.Fatalf("missing JSON pointer %s", pointer)
			}
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(item) {
				t.Fatalf("invalid JSON pointer %s", pointer)
			}
			v = item[i]
		default:
			t.Fatalf("invalid JSON pointer %s", pointer)
		}
	}
	return v
}

var wantSecurityHeaders = map[string]string{
	"X-Frame-Options": "DENY", "Content-Security-Policy": "frame-ancestors 'none'", "X-Content-Type-Options": "nosniff",
	"Referrer-Policy": "no-referrer", "Permissions-Policy": "camera=(), microphone=(), geolocation=()",
}

func cookieAttributes(t *testing.T, line string) (name, value string, attrs map[string]string) {
	t.Helper()
	parts := strings.Split(line, "; ")
	name, value, _ = strings.Cut(parts[0], "=")
	attrs = map[string]string{}
	for _, part := range parts[1:] {
		k, v, _ := strings.Cut(part, "=")
		attrs[k] = v
	}
	return name, value, attrs
}

func assertCookies(t *testing.T, w *httptest.ResponseRecorder, h *Handler, want []admintest.Cookie, session string) {
	t.Helper()
	lines := w.Header().Values("Set-Cookie")
	if len(want) == 0 && session != "" {
		want = []admintest.Cookie{{Name: sessionCookie, Value: "token", Path: "/admin", SameSite: "Lax", MaxAge: 43200, HTTPOnly: true}}
	}
	if len(lines) != len(want) {
		t.Fatalf("%d Set-Cookie lines, want %d: %q", len(lines), len(want), lines)
	}
	for i, c := range want {
		name, value, attrs := cookieAttributes(t, lines[i])
		_, httpOnly := attrs["HttpOnly"]
		_, secure := attrs["Secure"]
		_, domain := attrs["Domain"]
		if name != c.Name || attrs["Path"] != c.Path || attrs["SameSite"] != c.SameSite || attrs["Max-Age"] != strconv.Itoa(c.MaxAge) || httpOnly != c.HTTPOnly || secure != c.Secure || domain {
			t.Fatalf("cookie %q does not match %+v", lines[i], c)
		}
		switch c.Value {
		case "empty":
			if value != "" {
				t.Fatalf("cookie value %q", value)
			}
		case "token":
			h.sessions.mu.Lock()
			_, live := h.sessions.entries[value]
			h.sessions.mu.Unlock()
			if len(value) != 64 || !live || session != "" && value != session {
				t.Fatalf("cookie token %q live=%t", value, live)
			}
		default:
			t.Fatalf("unknown cookie value kind %q", c.Value)
		}
	}
}

func fillPlaceholders(t *testing.T, h *Handler, body []byte) []byte {
	t.Helper()
	pairs := []string{"{{password}}", fixturePassword, "{{bootstrap_token}}", fixtureBootstrapToken}
	if bytes.Contains(body, []byte("{{token_id}}")) {
		pairs = append(pairs, "{{token_id}}", h.store.ListTokens(fixtureUser(t, h).ID, h.now())[0].ID)
	}
	filled := fillTeamPlaceholders(t, h, strings.NewReplacer(pairs...).Replace(string(body)))
	if strings.Contains(filled, "{{") {
		t.Fatalf("unknown placeholder in %s", body)
	}
	return []byte(filled)
}

func replayCase(t *testing.T, h *Handler, key string, c admintest.Case) (w *httptest.ResponseRecorder, session string) {
	t.Helper()
	input := c.Request
	if c.ServerRequest != nil {
		input = *c.ServerRequest
	}
	session = fixtureSession(t, h, c.Fixture)
	var body []byte
	if !bytes.Equal(input.Body, []byte("null")) {
		body = fillPlaceholders(t, h, input.Body)
	}
	if input.Raw != nil {
		body = []byte(*input.Raw)
	}
	if input.RawRepeat != 0 {
		body = bytes.Repeat([]byte("x"), input.RawRepeat)
	}
	r := httptest.NewRequestWithContext(t.Context(), input.Method, fillTeamPlaceholders(t, h, input.Path), bytes.NewReader(body))
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
	if input.Host != "" {
		r.Host = input.Host
	}
	for name, values := range input.Headers {
		for _, value := range values {
			r.Header.Add(name, strings.ReplaceAll(value, "{{session}}", session))
		}
	}
	if input.Secret {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	if strings.HasSuffix(c.Fixture, "cross_origin") {
		r.Header.Set("Origin", "https://browser.example")
	}
	if strings.HasSuffix(c.Fixture, "remote_disabled") {
		r.RemoteAddr = "192.0.2.1:1000"
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, session
}

func TestSharedContractServerReplay(t *testing.T) {
	doc := contractDocument(t)
	cases := sharedCases(t)
	browser := 0
	for _, c := range cases {
		if c.BrowserOnly || doc["paths"].(map[string]any)[casePattern(t, doc, c.Request)].(map[string]any)[strings.ToLower(c.Request.Method)].(map[string]any)["x-browser-only"] == true {
			browser++
		}
	}
	t.Logf("replaying %d cases, %d of them browser-only", len(cases), browser)
	for _, c := range cases {
		t.Run(c.ID, func(t *testing.T) {
			schema := responseSchema(t, doc, c)
			synctest.Test(t, func(t *testing.T) {
				h, key := sharedFixture(t, c.Fixture)
				w, session := replayCase(t, h, key, c)
				if w.Code != c.Expect.Status {
					t.Fatalf("status %d want %d: %s", w.Code, c.Expect.Status, w.Body.String())
				}
				if w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("non-JSON content type or cacheable answer")
				}
				for name, value := range wantSecurityHeaders {
					if got := w.Header().Values(name); len(got) != 1 || got[0] != value {
						t.Fatalf("%s: %q", name, got)
					}
				}
				for name, values := range c.Expect.Headers {
					if got := w.Header().Values(name); !slices.Equal(got, values) {
						t.Fatalf("%s: %q want %q", name, got, values)
					}
				}
				assertCookies(t, w, h, c.Expect.Cookies, session)
				var actual, expected any
				if err := json.Unmarshal(w.Body.Bytes(), &actual); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(c.Expect.Body, &expected); err != nil {
					t.Fatal(err)
				}
				if err := schema.Validate(actual); err != nil {
					t.Fatal(err)
				}
				if err := schema.Validate(expected); err != nil {
					t.Fatal("invalid example", err)
				}
				if len(c.Expect.Compare) == 0 {
					t.Fatal("no comparison fields")
				}
				for _, list := range []string{"rules", "own", "shared"} {
					if got, want := budgetCount(actual, list), budgetCount(expected, list); got != want {
						t.Fatalf("%d entries in %s, want %d", got, list, want)
					}
				}
				for _, pointer := range c.Expect.Compare {
					if !reflect.DeepEqual(jsonPointer(t, actual, pointer), jsonPointer(t, expected, pointer)) {
						t.Fatalf("%s: actual %s expected %s", pointer, w.Body.String(), c.Expect.Body)
					}
				}
			})
		})
	}
}

func budgetCount(answer any, list string) int {
	object, _ := answer.(map[string]any)
	entries, _ := object[list].([]any)
	return len(entries)
}

func handlerReasonCodes(t *testing.T) []string {
	t.Helper()
	codes := map[string]bool{}
	for _, path := range []string{"http.go", "auth.go", "account_writes.go", "codex_login.go", "browser_http.go", "origin.go", "transport.go", "session.go", "console.go", "account_detail.go", "calls.go", "calls_errors.go", "calls_stats.go", "pricing.go", "events.go", "events_params.go", "gateway_reads.go", "capabilities.go", "my_account.go", "password_gate.go", "principal.go", "team.go", "team_users.go", "team_groups.go", "team_projects.go", "team_keys.go", "key_requests.go", "project_facts.go", "my_keys.go", "my_scope.go", "my_sources.go", "my_projects.go", "my_calls.go", "my_calls_rows.go", "my_calls_stats.go", "my_calls_params.go", "budgets.go", "budget_writes.go", "my_budgets.go", "reset_breaker.go", "price_overrides.go", "live.go"} {
		b, err := os.ReadFile(path) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, b, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:

				if path == "codex_login.go" && n.Name.Name == "completeLogin" {
					return false
				}
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok || (id.Name != "code" && id.Name != "result") || i >= len(n.Rhs) {
						continue
					}
					if lit, ok := n.Rhs[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						value, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						if id.Name == "code" || strings.HasPrefix(value, "reload_") || value == "bad_request" {
							codes[value] = true
						}
					}
				}
			case *ast.CallExpr:
				var callee string
				switch fn := n.Fun.(type) {
				case *ast.Ident:
					callee = fn.Name
				case *ast.SelectorExpr:
					callee = fn.Sel.Name
				}
				if !slices.Contains([]string{"writeError", "reject", "fail", "refuse"}, callee) {
					break
				}
				arg := n.Args[len(n.Args)-1]
				if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					codes[value] = true
				} else if id, ok := arg.(*ast.Ident); !ok || !slices.Contains([]string{"code", "result"}, id.Name) {
					t.Fatal("unhandled dynamic error reason")
				}
			}
			return true
		})
	}
	result := make([]string, 0, len(codes))
	for code := range codes {
		result = append(result, code)
	}
	result = append(result, "invalid_account")
	slices.Sort(result)
	return slices.Compact(result)
}

func caseCoverage(t *testing.T, doc map[string]any) map[string]map[string]bool {
	t.Helper()
	coverage := map[string]map[string]bool{}
	for _, c := range sharedCases(t) {
		key := strings.ToLower(c.Request.Method) + " " + casePattern(t, doc, c.Request)
		if coverage[key] == nil {
			coverage[key] = map[string]bool{}
		}
		code := "success"
		if c.Expect.Status != 200 {
			var wire struct{ Error struct{ Code string } }
			if err := json.Unmarshal(c.Expect.Body, &wire); err != nil {
				t.Fatal(err)
			}
			code = wire.Error.Code
		}
		coverage[key][code] = true
	}
	return coverage
}

var eventStreamRoutes = []string{"get /admin/v1/live/stream", "get /admin/v1/my/live/stream"}

func TestEventStreamRoutesMatchTheContract(t *testing.T) {
	var streams []string
	for path, methods := range contractDocument(t)["paths"].(map[string]any) {
		for method, op := range methods.(map[string]any) {
			content := op.(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)
			if _, stream := content["text/event-stream"]; stream {
				streams = append(streams, method+" "+path)
			} else if _, ok := content["application/json"]; !ok {
				t.Errorf("%s %s answers neither JSON nor an event stream", method, path)
			}
		}
	}
	slices.Sort(streams)
	if !slices.Equal(streams, eventStreamRoutes) {
		t.Fatalf("the contract streams %v, listed %v", streams, eventStreamRoutes)
	}
}

func TestSharedContractCoverage(t *testing.T) {
	doc := contractDocument(t)
	if doc["openapi"] != "3.1.0" {
		t.Fatal("expected OpenAPI 3.1")
	}
	if doc["info"] == nil || doc["security"] == nil {
		t.Fatal("missing OpenAPI metadata/security")
	}
	definitions, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range sharedCases(t) {
		if c.ID == "" || seen[c.ID] {
			t.Fatal("duplicate or empty case ID")
		}
		seen[c.ID] = true
	}
	coverage := caseCoverage(t, doc)
	var all, contractKeys, caseKeys []string
	for key := range coverage {
		caseKeys = append(caseKeys, key)
	}
	for path, methods := range definitions.Paths {
		for method, op := range methods {
			key := method + " " + path
			if op.BrowserOnly != (len(op.CLI.Command) == 0 && len(op.CLI.Parameters) == 0) || !op.BrowserOnly && (len(op.CLI.Command) == 0 || len(op.CLI.Parameters) == 0) || coverage[key]["success"] == slices.Contains(eventStreamRoutes, key) {
				t.Fatalf("incomplete route %s", key)
			}
			contractKeys = append(contractKeys, key)
			for _, code := range op.Reasons {
				if !coverage[key][code] && !slices.Contains(gateReasons, code) {
					t.Fatalf("%s missing case for %s", key, code)
				}
				all = append(all, code)
			}
			for code := range coverage[key] {
				if code != "success" && !slices.Contains(op.Reasons, code) {
					t.Fatalf("undocumented %s %s", key, code)
				}
			}
		}
	}
	slices.Sort(contractKeys)
	slices.Sort(caseKeys)
	if !slices.Equal(contractKeys, caseKeys) {
		t.Fatalf("contract routes %v differ from case requests %v", contractKeys, caseKeys)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	components := doc["components"].(map[string]any)
	errorSchema := components["schemas"].(map[string]any)["Error"].(map[string]any)
	enum := errorSchema["properties"].(map[string]any)["error"].(map[string]any)["properties"].(map[string]any)["code"].(map[string]any)["enum"].([]any)
	var declared []string
	for _, code := range enum {
		declared = append(declared, code.(string))
	}
	slices.Sort(declared)
	if !slices.Equal(all, declared) || !slices.Equal(declared, handlerReasonCodes(t)) {
		t.Fatalf("reason code mismatch routes=%v schema=%v handler=%v", all, declared, handlerReasonCodes(t))
	}
}
