package admin

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type teamPerson struct {
	t       *testing.T
	h       *Handler
	user    store.User
	session string
}

func signedIn(t *testing.T, h *Handler, name string) teamPerson {
	t.Helper()
	u := userNamed(t, h, name)
	return teamPerson{t: t, h: h, user: u, session: sessionFor(t, h, u)}
}

func (p teamPerson) token(permissions ...string) string {
	p.t.Helper()
	return issueToken(p.t, p.h.store, p.user.ID, permissions, nil, p.h.now())
}

func (p teamPerson) send(method, path, body string, modify ...func(*http.Request)) *httptest.ResponseRecorder {
	p.t.Helper()
	path = routePrefix + fillTeamPlaceholders(p.t, p.h, path)
	return request(p.t, p.h, "", method, path, fillTeamPlaceholders(p.t, p.h, body), browser(append([]func(*http.Request){withCookie(p.session)}, modify...)...))
}

func (p teamPerson) read(path string) map[string]any {
	p.t.Helper()
	return p.answer(p.send("GET", path, ""))
}

func (p teamPerson) write(path, body string) map[string]any {
	p.t.Helper()
	return p.answer(p.send("POST", path, body))
}

func (p teamPerson) answer(w *httptest.ResponseRecorder) map[string]any {
	p.t.Helper()
	var out map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		p.t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	return out
}

func (p teamPerson) refused(path, body string, status int, code string) {
	p.t.Helper()
	wantCode(p.t, p.send("POST", path, body), status, code)
}

func routeSample(pattern string) string {
	return strings.NewReplacer("{id}", "a", "{name}", "a").Replace(pattern)
}

var adminOnlyPaths = []string{
	"status", "config", "plugins", "counters", "reload", "accounts", "codex", "presets", "pricing", "events", "calls", "users", "groups", "projects", "keys", "budgets", "live",
}

func TestMembersAreRefusedEveryAdminOnlyRoute(t *testing.T) {
	h := teamWorld(t)
	alice := signedIn(t, h, "alice")
	token, member := alice.token(), store.RolePermissions(store.RoleMember)
	covered := map[string]bool{}
	var refusal []byte
	for _, r := range defaultRoutes() {
		if r.Open {
			continue
		}
		area, _, _ := strings.Cut(strings.TrimPrefix(r.Pattern, routePrefix), "/")
		allowed := slices.Contains(member, r.Permission)
		if allowed != (area == "my") {
			t.Fatalf("%s %s: a member's permission is %t", r.Method, r.Pattern, allowed)
		}
		if allowed {
			continue
		}
		covered[area] = true
		target := strings.TrimPrefix(routeSample(r.Pattern), routePrefix)
		spy := &spyBody{}
		w := alice.send(r.Method, target, "", func(q *http.Request) { q.Body = spy })
		wantCode(t, w, 403, "forbidden")
		if refusal == nil {
			refusal = bytes.Clone(w.Body.Bytes())
		}
		if !bytes.Equal(refusal, w.Body.Bytes()) || spy.reads != 0 {
			t.Fatalf("%s %s: body %s, %d reads", r.Method, r.Pattern, w.Body.String(), spy.reads)
		}
		code := "forbidden"
		if r.BrowserOnly {
			code = "browser_session_required"
		}
		wantCode(t, request(t, h, token, r.Method, routeSample(r.Pattern), "", nil), 403, code)
	}
	if got := slices.Sorted(maps.Keys(covered)); !slices.Equal(got, slices.Sorted(slices.Values(adminOnlyPaths))) {
		t.Fatalf("areas refused to members: %v", got)
	}
}

func TestTeamBrowserOnlyRoutesRefuseTokensBeforeTheBody(t *testing.T) {
	want := []string{
		"budgets/create", "budgets/delete", "budgets/reset", "budgets/update", "keys", "keys/access", "keys/derive", "keys/rotate", "live/stream",
		"my/budgets/create", "my/budgets/delete", "my/budgets/reset", "my/budgets/update", "my/keys", "my/keys/derive", "my/keys/narrow", "my/keys/rotate", "my/live/stream", "my/password", "my/tokens",
		"pricing/overrides/delete", "pricing/overrides/set",
		"users", "users/enable", "users/reset-password", "users/role",
	}
	var got []string
	h := teamWorld(t)
	tokens := []string{signedIn(t, h, fixtureUsername).token(), signedIn(t, h, fixtureUsername).token("gateway.read"), signedIn(t, h, "alice").token("auth.manage_own_tokens")}
	for _, r := range defaultRoutes() {
		if !r.BrowserOnly {
			continue
		}
		got = append(got, strings.TrimPrefix(r.Pattern, routePrefix))
		for _, token := range tokens {
			spy := &spyBody{}
			w := request(t, h, token, r.Method, r.Pattern, "", func(q *http.Request) { q.Body = spy })
			if wantCode(t, w, 403, "browser_session_required"); spy.reads != 0 {
				t.Fatal("the body was read before the channel check", r.Pattern)
			}
		}
	}
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Fatalf("browser-only routes: %v", got)
	}
}

func TestForeignAndUnknownTargetsAnswerTheSame(t *testing.T) {
	h := teamWorld(t)
	alice := signedIn(t, h, "alice")
	rows := []struct {
		method, path, body string
		foreign, unknown   string
	}{
		{"GET", "my/projects/@", "", "hidden", "no-such"},
		{"GET", "my/projects/@", "", "departed", "none"},
		{"GET", "my/projects/@", "", "~bob", "~nobody"},
		{"GET", "my/calls/@", "", "18", "999"},
		{"GET", "my/calls/@", "", "22", "998"},
		{"GET", "my/calls?key_id=@", "", "{{key:bob-key}}", "key_unknown"},
		{"GET", "my/calls?segment=running&key_id=@", "", "{{key:bob-key}}", "key_unknown"},
		{"GET", "my/calls?project=@", "", "hidden", "no-such"},
		{"GET", "my/calls?segment=running&project=@", "", "hidden", "no-such"},
		{"GET", "my/calls/stats?key_id=@", "", "{{key:bob-key}}", "key_unknown"},
		{"GET", "my/calls/stats?project=@", "", "~bob", "~nobody"},
		{"GET", "my/keys/@", "", "{{key:bob-key}}", "key_unknown"},
		{"POST", "my/keys/derive", `{"parent_id":"@","name":"child"}`, "{{key:bob-key}}", "key_unknown"},
		{"POST", "my/keys/rotate", `{"id":"@"}`, "{{key:bob-key}}", "key_unknown"},
		{"POST", "my/keys/narrow", `{"id":"@","no_project":"reject"}`, "{{key:bob-key}}", "key_unknown"},
		{"POST", "my/keys/narrow", `{"id":"@","projects":["no-such"]}`, "{{key:bob-key}}", "key_unknown"},
		{"POST", "my/keys/disable", `{"id":"@"}`, "{{key:bob-key}}", "key_unknown"},
	}
	before := h.store.ListKeys(true)
	var refusal []byte
	for _, row := range rows {
		for _, target := range []string{row.foreign, row.unknown} {
			fill := func(text string) string { return strings.ReplaceAll(text, "@", target) }
			w := alice.send(row.method, fill(row.path), fill(row.body))
			wantCode(t, w, 404, "not_found")
			if refusal == nil {
				refusal = bytes.Clone(w.Body.Bytes())
			}
			if !bytes.Equal(refusal, w.Body.Bytes()) {
				t.Fatalf("%s %s %s: %s", row.method, fill(row.path), fill(row.body), w.Body.String())
			}
		}
	}
	if after := h.store.ListKeys(true); !equalJSON(t, before, after) {
		t.Fatal("a refused request changed a key")
	}
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	left, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	right, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(left, right)
}

func TestUnauthorizedAndUnknownReferencesAnswerTheSame(t *testing.T) {
	h := teamWorld(t)
	alice := signedIn(t, h, "alice")
	references := []struct{ field, foreign, unknown string }{
		{`"projects":["@"]`, "hidden", "no-such"},
		{`"projects":["shared","@"]`, "departed", "no-such"},
		{`"bound_project":"@"`, "hidden", "no-such"},
		{`"bound_project":"@"`, "~bob", "~nobody"},
		{`"model_access":{"models":["@"]}`, "vip-model", "no-such"},
		{`"source_access":{"accounts":["@"]}`, "vip-1", "no-such"},
		{`"source_access":{"source_tags":["@"]}`, "vip", "no-such"},
		{`"source_access":{"source_tags":["@"]}`, "eu", "no-such"},
	}
	before := h.store.ListKeys(true)
	var refusal []byte
	for route, body := range map[string]string{
		"my/keys": `{"name":"new",$}`, "my/keys/derive": `{"parent_id":"{{key:laptop}}","name":"child",$}`, "my/keys/narrow": `{"id":"{{key:laptop}}",$}`,
	} {
		for _, reference := range references {
			if route == "my/keys/narrow" && strings.HasPrefix(reference.field, `"bound_project"`) {
				continue
			}
			for _, target := range []string{reference.foreign, reference.unknown} {
				filled := strings.ReplaceAll(body, "$", strings.ReplaceAll(reference.field, "@", target))
				w := alice.send("POST", route, filled)
				if wantCode(t, w, 400, "invalid_scope"); refusal == nil {
					refusal = bytes.Clone(w.Body.Bytes())
				}
				if !bytes.Equal(refusal, w.Body.Bytes()) {
					t.Fatalf("%s %s: %s", route, filled, w.Body.String())
				}
			}
		}
	}
	if !equalJSON(t, before, h.store.ListKeys(true)) {
		t.Fatal("a refused request changed a key")
	}
}

const (
	myFilterNames = "period start_time end_time call_id project declared_project key_id session call_kind protocol ingress policy policy_source deadline_source model candidate_model " +
		"outcome reason code stop category mark admission segment status upstream_status stream cache_hit direct_key queued waited failed switched code_missing cost_missing list_unpriced"
	myListNames     = myFilterNames + " phase measure sort_by order offset limit"
	myStatsNames    = myFilterNames + " dimension"
	myRowNames      = "id process_start started_at ended_at project declared_project key_id session call_kind protocol ingress stream cache_hit direct_key model served_model policy policy_source deadline_s deadline_source outcome reason code stop status segment attempts failed_attempts blocked_failures switches queued_ms waited_ms duration_ms usage phase stage phase_ms next_attempt_at account last_failure list_cost_micros list_unpriced"
	myDetailNames   = myRowNames + " snapshot_at released_at keepalives retry_after_s omitted_attempts omitted_waits detail_available stats sent_headers attempt_records waits " + myMoneyNames
	myAttemptNames  = "seq round continues reasks sub sent probe account model upstream_model admission stop_reason category breaker judge status start end next marks cooled usage admission_wait_ms first_event_ms generation_ms list_cost_micros"
	myMetricNames   = "calls segments outcomes codes attempts failed_attempts blocked_failures blocked_by_category switches switched_calls queued_calls waited_calls call_hours sessions usage waits waits_partial last_call_at list_cost_micros list_unpriced_calls cost_missing_calls"
	mySourceNames   = "id preset matched_source_tags models state scoped_callable cooldown_until model_cooldowns breaker_state admission"
	myProjectNames  = "name is_personal origin policy deadline max_concurrency queue_limit queue_wait_s models own_summary"
	myMoneyNames    = "currency display_currency display_rate display_rate_source display_rate_at display_rate_stale"
	myOwnBudgets    = mySharedBudgets + " key_id note target_missing created_at updated_at unpriced_attempts would_reject_calls backfilling"
	mySharedBudgets = "id origin managed_by editable project model_pattern matched_models matched_model_count metric cap cap_currency cycle cycle_hours enforce cycle_start cycle_end counted_since used reserved estimated cap_reached problem"
	myBudgetNames   = "snapshot_at timezone unpriced token_weights own shared " + myMoneyNames
	myWeightNames   = "input output cache_read cache_write cache_write_1h"
	myKeyNames      = "id name owner_id parent_id origin bound_project projects no_project model_access source_access has_revoked_entries allowed_cidrs status created_at expires_at archived_at"
)

func routeQuery(t *testing.T, pattern string) []string {
	t.Helper()
	for _, r := range defaultRoutes() {
		if r.Method == http.MethodGet && r.Pattern == routePrefix+pattern {
			names := make([]string, len(r.Query))
			for i, p := range r.Query {
				names[i] = p.Name
			}
			slices.Sort(names)
			return names
		}
	}
	t.Fatalf("no route %s", pattern)
	return nil
}

func TestMemberQueriesAcceptOnlyTheirOwnParameters(t *testing.T) {
	alice := signedIn(t, teamWorld(t), "alice")
	refused := map[string]string{
		"account": "std-1", "adapter": "openai", "skip_reason": "cooling", "event": "none", "event_impact": "waited", "while_full": "shared", "owner": alice.user.ID, "surprise": "1", "pricing_status": "priced",
	}
	for pattern, row := range map[string]struct {
		names string
		count int
	}{"my/calls": {myListNames, 42}, "my/calls/stats": {myStatsNames, 37}} {
		want := strings.Fields(row.names)
		slices.Sort(want)
		if got := routeQuery(t, pattern); !slices.Equal(got, want) || len(got) != row.count {
			t.Fatalf("%s takes %d parameters: %v", pattern, len(got), got)
		}
		for name, value := range refused {
			wantCode(t, alice.send("GET", pattern+"?"+name+"="+value, ""), 400, "bad_request")
		}
	}
	for _, query := range []string{"dimension=account", "dimension=adapter", "segment=running", "phase=in_attempt", "limit=5"} {
		wantCode(t, alice.send("GET", "my/calls/stats?"+query, ""), 400, "bad_request")
	}
	wantCode(t, alice.send("GET", "my/calls?sort_by=cost", ""), 400, "bad_request")
	for _, path := range []string{"my/sources", "my/projects", "my/projects/shared", "my/calls/17", "my/keys/{{key:laptop}}"} {
		wantCode(t, alice.send("GET", path+"?limit=1", ""), 400, "bad_request")
	}
}

func onlyFields(t *testing.T, where string, value any, names string, optional ...string) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s is not an object: %v", where, value)
	}
	want := strings.Fields(names)
	for name := range object {
		if !slices.Contains(want, name) && !slices.Contains(optional, name) {
			t.Fatalf("%s has the field %q", where, name)
		}
	}
	for _, name := range want {
		if _, given := object[name]; !given {
			t.Fatalf("%s lacks the field %q", where, name)
		}
	}
	return object
}

func items(t *testing.T, value any) []any {
	t.Helper()
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		t.Fatalf("not a filled list: %v", value)
	}
	return list
}

func checkCallRow(t *testing.T, where string, row map[string]any) {
	t.Helper()
	if row["last_failure"] != nil {
		onlyFields(t, where+" last_failure", row["last_failure"], "account model status category marks at")
	}
	for _, usage := range row["usage"].(map[string]any) {
		onlyFields(t, where+" usage", usage, "value unit source")
	}
}

func TestMemberAnswersHoldOnlyTheListedFields(t *testing.T) {
	alice := signedIn(t, teamWorld(t), "alice")
	sources := onlyFields(t, "sources", alice.read("my/sources"), "snapshot_at summary sources")
	onlyFields(t, "summary", sources["summary"], "total scoped_callable")
	for _, item := range items(t, sources["sources"]) {
		source := onlyFields(t, "source", item, mySourceNames)
		onlyFields(t, "admission", source["admission"], "active queued")
		for _, cooldown := range source["model_cooldowns"].([]any) {
			onlyFields(t, "model cooldown", cooldown, "model until")
		}
	}
	for _, item := range append(items(t, onlyFields(t, "projects", alice.read("my/projects"), "projects")["projects"]), alice.read("my/projects/shared")) {
		project := onlyFields(t, "project", item, myProjectNames)
		onlyFields(t, "own_summary", project["own_summary"], "from to calls recovered not_recovered usage list_cost_micros list_unpriced_calls cost_missing_calls "+myMoneyNames)
	}
	for _, query := range []string{"", "?segment=running"} {
		answer := onlyFields(t, "calls", alice.read("my/calls"+query), "snapshot_at window total offset limit rows "+myMoneyNames)
		onlyFields(t, "window", answer["window"], "from to requested_from period clipped")
		for _, item := range items(t, answer["rows"]) {
			checkCallRow(t, "row", onlyFields(t, "row", item, myRowNames))
		}
	}
	for _, id := range []string{"17", "19", "21"} {
		detail := onlyFields(t, "call "+id, alice.read("my/calls/"+id), myDetailNames)
		checkCallRow(t, "call "+id, detail)
		if detail["stats"] != nil {
			onlyFields(t, "stats", detail["stats"], "failed_attempts blocked_failures switches queued_ms waited_ms")
		}
		for _, item := range detail["attempt_records"].([]any) {
			if attempt := onlyFields(t, "attempt", item, myAttemptNames); attempt["cooled"] != nil {
				onlyFields(t, "cooled", attempt["cooled"], "scope model reason until")
			}
		}
		for _, item := range detail["waits"].([]any) {
			onlyFields(t, "wait", item, "stage account seq start duration_ms")
		}
		sent, _ := detail["sent_headers"].(map[string]any)
		for name := range sent {
			if name != sentAccountHeader && !slices.Contains(mySentHeaders, name) {
				t.Fatalf("call %s shows the header %s", id, name)
			}
		}
	}
	stats := onlyFields(t, "call stats", alice.read("my/calls/stats?dimension=project"), "snapshot_at window bucket_ms total groups buckets "+myMoneyNames)
	onlyFields(t, "total", stats["total"], myMetricNames)
	for _, item := range items(t, stats["groups"]) {
		onlyFields(t, "group", item, myMetricNames+" key buckets")
	}
	onlyFields(t, "bucket", items(t, stats["buckets"])[0], "from to calls segments list_cost_micros")
	for _, item := range append(items(t, alice.read("my/keys?include_archived=true")["keys"]), alice.read("my/keys/{{key:old}}")) {
		onlyFields(t, "key", item, myKeyNames)
	}
}

func TestMemberAnswersNeverNameForeignOrPrivateThings(t *testing.T) {
	h := teamWorld(t)
	alice := signedIn(t, h, "alice")
	private := []string{
		"vip-1", `"vip"`, `"eu"`, "bob", "carol", "hidden", keyNamed(t, h, "bob-key").ID, userNamed(t, h, "bob").ID, "private", "X-Godwit-Request-Id", "X-Godwit-Error",
		`"message"`, `"upstream_error_body"`, `"summaries"`, `"skips"`, `"omitted_skips"`, `"events"`, `"attempt_path"`, `"error"`, `"request_id"`, `"adapter"`,
		`"credential"`, `"proxy"`, `"settings"`, `"quota"`, `"top_up_url"`, `"discovery"`, `"members"`, `"hash"`, `"secret"`, `"prefix"`,
	}
	for _, path := range []string{
		"my/sources", "my/projects", "my/projects/shared", "my/calls", "my/calls?segment=running", "my/calls?project=departed", "my/calls/17", "my/calls/19", "my/calls/21",
		"my/calls/stats", "my/calls/stats?dimension=project", "my/calls/stats?dimension=key_id", "my/keys?include_archived=true",
	} {
		w := alice.send("GET", path, "")
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		for _, text := range private {
			if strings.Contains(w.Body.String(), text) {
				t.Errorf("%s shows %s: %s", path, text, w.Body.String())
			}
		}
	}
}

func myRowIDs(t *testing.T, answer map[string]any) []string {
	t.Helper()
	ids := []string{}
	for _, row := range answer["rows"].([]any) {
		ids = append(ids, row.(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	return ids
}

func TestMemberCallsCoverTheWholeOwnKeyTreeOnly(t *testing.T) {
	h := teamWorld(t)
	alice := signedIn(t, h, "alice")
	for query, want := range map[string][]string{
		"": {"17", "19"}, "?segment=running": {"21"}, "?key_id={{key:old}}": {"19"}, "?key_id={{key:laptop}}": {"17"}, "?project=shared": {"17"}, "?project=departed": {"19"},
		"?project=none": {}, "?project=eval": {}, "?project=~alice": {}, "?call_id=18": {}, "?segment=running&project=shared": {"21"}, "?segment=running&project=departed": {},
	} {
		if got := myRowIDs(t, alice.read("my/calls"+query)); !slices.Equal(got, want) {
			t.Errorf("my/calls%s: %v, want %v", query, got, want)
		}
	}
	for query, want := range map[string]float64{"": 2, "?project=shared": 1, "?project=none": 0, "?key_id={{key:ci}}": 0} {
		if got := alice.read("my/calls/stats" + query)["total"].(map[string]any)["calls"]; got != want {
			t.Errorf("my/calls/stats%s counts %v, want %v", query, got, want)
		}
	}
	carol := userNamed(t, h, "carol")
	if ids := h.ownKeyIDs(carol.ID); ids == nil || len(*ids) != 1 {
		t.Fatalf("carol's keys: %v", ids)
	}
	actor := store.AuditActor{UserID: userNamed(t, h, fixtureUsername).ID, AuthMethod: store.AuthSession}
	if _, err := h.store.CreateUser("newcomer", fixturePassword, store.RoleMember, actor, h.now()); err != nil {
		t.Fatal(err)
	}
	who := principal{user: userNamed(t, h, "newcomer"), method: store.AuthSession}
	filter, err := h.ownCalls(t.Context(), who, ledgerapi.Filter{}, h.now())
	if err != nil || filter.KeyIDs == nil || len(*filter.KeyIDs) != 0 {
		t.Fatalf("a user without keys is not limited: %+v %v", filter, err)
	}
}

func accountOf(t *testing.T, value any) any {
	t.Helper()
	object := value.(map[string]any)
	account, given := object["account"]
	if !given {
		t.Fatalf("no account field: %v", object)
	}
	return account
}

func TestRevokedAccessIsRedactedAtReadTime(t *testing.T) {
	h := teamWorld(t)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	call := alice.read("my/calls/17")
	if accountOf(t, call) != "own-1" || call["sent_headers"].(map[string]any)[sentAccountHeader] != "own-1" {
		t.Fatalf("a granted account is hidden: %v", call["account"])
	}
	if key := alice.read("my/keys/{{key:laptop}}"); key["has_revoked_entries"] != false {
		t.Fatal(key)
	}
	admin.write("users/access", `{"id":"{{user:alice}}","extra_sources":null}`)
	admin.write("groups/update", `{"name":"research","model_access":{"models":["m"]}}`)
	call = alice.read("my/calls/17")
	if _, given := call["sent_headers"].(map[string]any)[sentAccountHeader]; given || accountOf(t, call) != nil {
		t.Fatalf("a revoked account is shown: %v", call)
	}
	for _, field := range []string{"attempt_records", "waits"} {
		for _, item := range call[field].([]any) {
			if account := accountOf(t, item); account != nil {
				t.Fatalf("%s shows %v", field, account)
			}
		}
	}
	for _, path := range []string{"my/calls", "my/calls?segment=running"} {
		for _, item := range items(t, alice.read(path)["rows"]) {
			if failure := item.(map[string]any)["last_failure"]; accountOf(t, item) != nil || failure != nil && accountOf(t, failure) != nil {
				t.Fatalf("%s shows a revoked account: %v", path, item)
			}
		}
	}
	key := alice.read("my/keys/{{key:laptop}}")
	access, models := key["source_access"].(map[string]any), key["model_access"].(map[string]any)["models"]
	if key["has_revoked_entries"] != true || len(access["accounts"].([]any)) != 0 || !equalJSON(t, access["source_tags"], []string{"standard"}) || !equalJSON(t, models, []string{"m"}) {
		t.Fatalf("revoked key entries are shown: %v", key)
	}
	if body := alice.send("GET", "my/sources", "").Body.String(); strings.Contains(body, "own-1") {
		t.Fatal(body)
	}
	if stored := admin.read("keys/{{key:laptop}}"); !equalJSON(t, stored["model_access"].(map[string]any)["models"], []string{"m", "n"}) {
		t.Fatalf("the stored key was changed: %v", stored)
	}
	admin.write("users/access", `{"id":"{{user:alice}}","extra_sources":{"accounts":["own-1"]}}`)
	if account := accountOf(t, alice.read("my/calls/17")); account != "own-1" {
		t.Fatalf("a grant given back is still hidden: %v", account)
	}
}

func sourceNamed(t *testing.T, answer map[string]any, id string) map[string]any {
	t.Helper()
	for _, item := range items(t, answer["sources"]) {
		if source := item.(map[string]any); source["id"] == id {
			return source
		}
	}
	t.Fatalf("no source %s in %v", id, answer)
	return nil
}

func TestMemberSourcesFollowTheGrants(t *testing.T) {
	h := teamWorld(t)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	check := func(id string, tags, models []string, callable bool) {
		t.Helper()
		source := sourceNamed(t, alice.read("my/sources"), id)
		if !equalJSON(t, source["matched_source_tags"], tags) || !equalJSON(t, source["models"], models) || source["scoped_callable"] != callable {
			t.Fatalf("%s: %v", id, source)
		}
	}
	check("std-1", []string{"standard"}, []string{"m", "n"}, true)
	check("own-1", []string{}, []string{"m", "n"}, true)
	own := sourceNamed(t, alice.read("my/sources"), "own-1")
	if !equalJSON(t, own["model_cooldowns"], []map[string]string{{"model": "n", "until": "2026-01-02T00:01:30.000Z"}}) {
		t.Fatalf("cooldowns: %v", own["model_cooldowns"])
	}
	admin.write("users/access", `{"id":"{{user:alice}}","restrict_models":{"models":["n"]}}`)
	check("own-1", []string{}, []string{"n"}, false)
	if summary := alice.read("my/sources")["summary"]; !equalJSON(t, summary, map[string]int{"total": 2, "scoped_callable": 1}) {
		t.Fatalf("summary: %v", summary)
	}
	admin.write("users/access", `{"id":"{{user:alice}}","restrict_models":null,"extra_sources":{"accounts":["vip-1"]}}`)
	check("vip-1", []string{}, []string{"m"}, true)
	admin.write("groups/update", `{"name":"research","source_access":{"all":true}}`)
	check("std-1", []string{"eu", "standard"}, []string{"m", "n"}, true)
	check("vip-1", []string{"vip"}, []string{"m"}, true)
	admin.write("groups/delete", `{"name":"research"}`)
	admin.write("users/access", `{"id":"{{user:alice}}","extra_sources":null}`)
	if answer := alice.read("my/sources"); len(answer["sources"].([]any)) != 0 || !equalJSON(t, answer["summary"], map[string]int{"total": 0, "scoped_callable": 0}) {
		t.Fatalf("a member without grants sees %v", answer)
	}
	if everything := admin.read("my/sources"); len(everything["sources"].([]any)) != 3 {
		t.Fatalf("the administrator's own view: %v", everything)
	}
}
