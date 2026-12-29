package admin

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

var gateReasons = []string{"admin_uninitialized", "auth_busy", "banned", "cross_origin", "forbidden", "internal_error", "method_not_allowed", "password_change_required", "remote_disabled"}

var gateBodies = map[string]string{ //nolint:gosec
	bootstrapPath:  `{"bootstrap_token":"` + fixtureBootstrapToken + `","username":"root","password":"init-password-1"}`,
	signInPath:     signInBody(fixturePassword),
	myPasswordPath: `{"current_password":"` + fixturePassword + `","new_password":"new-password-2"}`,
	myTokensPath:   `{"name":"ci-token"}`,

	routePrefix + "users":                `{"username":"dora","role":"member","password":"` + fixturePassword + `"}`,
	routePrefix + "users/reset-password": `{"id":"{{user:alice}}","password":"` + fixturePassword + `"}`,
	routePrefix + "users/enable":         `{"id":"{{user:carol}}","password":"` + fixturePassword + `"}`,
}

var pathValue = strings.NewReplacer("{id}", "a", "{name}", "a")

func memberSession(t *testing.T, h *Handler) string {
	t.Helper()
	user, err := h.store.CreateUser("member", fixturePassword, store.RoleMember, store.AuditActor{AuthMethod: store.AuthCLIOffline}, h.now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.ChangeOwnPasswordWithHash(user.ID, fixtureHash(t), store.AuditActor{UserID: user.ID, AuthMethod: store.AuthSession}, h.now()); err != nil {
		t.Fatal(err)
	}
	user, _ = h.store.UserByID(user.ID)
	token, _, err := h.sessions.create(user, h.now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func requirePermission(t *testing.T, h *Handler, pattern, permission string) {
	t.Helper()
	routes := defaultRoutes()
	for i := range routes {
		if routes[i].Pattern == pattern {
			routes[i].Permission = permission
		}
	}
	table, err := newRouteTable(routes)
	if err != nil {
		t.Fatal(err)
	}
	h.routes = table
}

func gateRequest(t *testing.T, method, pattern, code string, browserOnly bool) *httptest.ResponseRecorder {
	t.Helper()
	fixture := "normal"
	if pattern == bootstrapPath || code == "admin_uninitialized" {
		fixture = "uninitialized"
	}
	body := gateBodies[pattern]
	if code == "auth_busy" && strings.Contains(body, "{{user:") {
		fixture = "team"
	}
	h, key := sharedFixture(t, fixture)
	path := pathValue.Replace(pattern)
	switch {
	case method == http.MethodGet:
		body = ""
	case fixture == "team":
		body = fillTeamPlaceholders(t, h, body)
	}
	session := ""
	if browserOnly && h.store.Initialized() {
		var err error
		if session, _, err = h.sessions.create(fixtureUser(t, h), h.now()); err != nil {
			t.Fatal(err)
		}
	}
	remote, origin := "127.0.0.1:1000", "http://localhost"
	switch code {
	case "auth_busy":
		for range hashSlots {
			h.hashing <- struct{}{}
		}
	case "banned":
		h.loopback.bannedUntil = h.now().Add(time.Hour)
	case "cross_origin":
		origin = "https://browser.example"
	case "remote_disabled":
		remote = "192.0.2.1:1000"
	case "internal_error":
		h.now = func() time.Time { panic("fixture clock failure") }
	case "method_not_allowed":
		method = http.MethodDelete
	case "password_change_required":
		key = mustChangeToken(t, h.store)
		if browserOnly && pattern != myPasswordPath {
			user, _ := h.store.UserByUsername("invited")
			session, _, _ = h.sessions.create(user, h.now())
		}
	case "forbidden":
		requirePermission(t, h, pattern, "team.manage")
		session = memberSession(t, h)
		key = issueToken(t, h.store, fixtureUser(t, h).ID, []string{"auth.manage_own_tokens"}, nil, h.now())
	}
	useBrowser := (browserOnly || code == "cross_origin") && (code != "password_change_required" || pattern != myPasswordPath)
	return request(t, h, "", method, path, body, func(r *http.Request) {
		r.RemoteAddr = remote
		if useBrowser {
			r.Header.Set("Origin", origin)
			if session != "" {
				withCookie(session)(r)
			}
			return
		}
		r.Header.Set("Authorization", "Bearer "+key)
	})
}

func TestContractDeclaresAllGateReasons(t *testing.T) {
	doc := contractDocument(t)
	definitions, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	check := func(method, pattern, reason, status string) {
		t.Helper()
		op, ok := definitions.Paths[pattern][strings.ToLower(method)]
		if !ok {
			t.Fatalf("missing contract operation %s %s", method, pattern)
		}
		if !slices.Contains(op.Reasons, reason) {
			t.Errorf("%s %s missing x-reason-codes entry %q", method, pattern, reason)
		}
		resps := paths[pattern].(map[string]any)[strings.ToLower(method)].(map[string]any)["responses"].(map[string]any)
		if _, has := resps[status]; !has {
			t.Errorf("%s %s missing HTTP %s response for %q", method, pattern, status, reason)
		}
	}
	for _, rt := range defaultRoutes() {
		if rt.Pattern != capabilitiesPath {
			check(rt.Method, rt.Pattern, "admin_uninitialized", "503")
		}
		if !rt.Open {
			check(rt.Method, rt.Pattern, "forbidden", "403")
		}
		check(rt.Method, rt.Pattern, "password_change_required", "403")
		if rt.BrowserOnly {
			check(rt.Method, rt.Pattern, "browser_session_required", "403")
		}
	}
	for _, pattern := range []string{signInPath, signOutPath} {
		check(http.MethodPost, pattern, "admin_uninitialized", "503")
	}
}

func TestGateReasonsWithoutASharedCase(t *testing.T) {
	doc := contractDocument(t)
	definitions, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	coverage := caseCoverage(t, doc)
	for _, pattern := range slices.Sorted(maps.Keys(definitions.Paths)) {
		for method, op := range definitions.Paths[pattern] {
			for _, code := range op.Reasons {
				if coverage[method+" "+pattern][code] {
					continue
				}
				t.Run(method+" "+pattern+" "+code, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						w := gateRequest(t, strings.ToUpper(method), pattern, code, op.BrowserOnly)
						var wire struct{ Error struct{ Code string } }
						if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || wire.Error.Code != code {
							t.Fatalf("%d %s, want %s", w.Code, w.Body.String(), code)
						}
						var c admintest.Case
						c.ID, c.Request.Method, c.Request.Path, c.Expect.Status = code, method, pathValue.Replace(pattern), w.Code
						var body any
						if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
							t.Fatal(err)
						}
						if err := responseSchema(t, doc, c).Validate(body); err != nil {
							t.Fatal(err)
						}
						if retry := w.Header().Get("Retry-After"); (code == "banned" || code == "auth_busy") != (retry != "") {
							t.Fatal("Retry-After", retry)
						} else if n, err := strconv.Atoi(retry); retry != "" && (err != nil || n < 1) {
							t.Fatal("Retry-After", retry)
						}
					})
				})
			}
		}
	}
}
