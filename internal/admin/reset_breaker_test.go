package admin

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

const resetBreakerPath = routePrefix + "accounts/reset-breaker"

func TestResetBreakerNeedsTheAccountPermission(t *testing.T) {
	h, _ := sharedFixture(t, "breaker_open")
	member := memberSession(t, h)
	owner := fixtureUser(t, h).ID
	wantCode(t, request(t, h, "", "POST", resetBreakerPath, `{"account":"a"}`, nil), 401, "unauthorized")
	wantCode(t, request(t, h, "", "POST", resetBreakerPath, `{"account":"a"}`, func(r *http.Request) {
		withCookie(member)(r)
		r.Header.Set("Origin", "http://localhost")
	}), 403, "forbidden")
	for _, permissions := range [][]string{{"auth.manage_own_tokens"}, {"accounts.read_all"}} {
		key := issueToken(t, h.store, owner, permissions, nil, h.now())
		wantCode(t, request(t, h, key, "POST", resetBreakerPath, `{"account":"a"}`, nil), 403, "forbidden")
	}
	key := issueToken(t, h.store, owner, []string{"accounts.manage"}, nil, h.now())
	if w := request(t, h, key, "POST", resetBreakerPath, `{"account":"a"}`, nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestResetBreakerWritesItsResultToTheAuditLine(t *testing.T) {
	for _, tc := range []struct{ fixture, account, result string }{
		{"breaker_open", "a", "reset"},
		{"breaker_half_open", "a", "not_reset"},
		{"breaker_closed", "a", "not_reset"},
		{"account_not_found", "gone", "account_not_found"},
		{"template_account", "tpl", "template_account"},
	} {
		h, key := sharedFixture(t, tc.fixture)
		logs := captureLogs(h)
		request(t, h, key, "POST", resetBreakerPath, `{"account":"`+tc.account+`"}`, nil)
		want := `"operation":"` + resetBreakerPath + `","account":"` + tc.account + `","peer":"127.0.0.1:1000","result":"` + tc.result + `","actor_user_id":"` + fixtureUser(t, h).ID + `","auth_method":"admin_token"`
		if strings.Count(logs.String(), want) != 1 || strings.Contains(logs.String(), key) {
			t.Fatalf("%s: want one line with %s in %s", tc.fixture, want, logs.String())
		}
	}
	h, key, b := adminFixture(t, false)
	b.err = errors.New("fixture breaker failure")
	w := request(t, h, key, "POST", resetBreakerPath, `{"account":"a"}`, nil)
	wantCode(t, w, 500, "internal_error")
	if strings.Contains(w.Body.String(), "fixture breaker failure") {
		t.Fatal("the answer shows the cause", w.Body.String())
	}
}

func TestClearCooldownAnswersAsBefore(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	w := request(t, h, key, "POST", routePrefix+"accounts/clear-cooldown", `{"account":"a"}`, nil)
	want := `{"account":"a","cleared":{"account_cooldown":true,"model_cooldowns":2},"remaining":{"breaker":"closed","breaker_open_until":null,"credential_locked":true}}`
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
		t.Fatal(w.Code, w.Body.String())
	}
}
