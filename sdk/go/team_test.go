package godwit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPartialUpdateBodies(t *testing.T) {
	var target, body string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		content, _ := io.ReadAll(r.Body)
		target, body = r.RequestURI, string(content)
		w.WriteHeader(http.StatusConflict)
	}, Options{})
	ctx, admin := t.Context(), client.Admin
	project := func(request UpdateProjectRequest) func() error {
		request.Name = "lab/eval"
		return func() error { _, err := admin.UpdateProject(ctx, request); return err }
	}
	access := func(request UserAccessRequest) func() error {
		request.ID = "usr_1"
		return func() error { _, err := admin.ChangeUserAccess(ctx, request); return err }
	}
	group := func(request UpdateGroupRequest) func() error {
		request.Name = "research"
		return func() error { _, err := admin.UpdateGroup(ctx, request); return err }
	}
	create := func(request ProjectSettingsRequest) func() error {
		return func() error { _, err := admin.CreateProject(ctx, request); return err }
	}
	const projects, users, groups = "/admin/v1/projects/update", "/admin/v1/users/access", "/admin/v1/groups/update"
	tests := map[string]struct {
		call         func() error
		target, body string
	}{
		"project value": {project(UpdateProjectRequest{MaxConcurrency: Set(int64(0))}), projects, `{"name":"lab/eval","max_concurrency":0}`},
		"project null":  {project(UpdateProjectRequest{Policy: Null[string]()}), projects, `{"name":"lab/eval","policy":null}`},
		"project mixed": {project(UpdateProjectRequest{
			Deadline: Set("none"), Models: Set([]string{"a<b"}), Accounts: Null[[]string](),
		}), projects, `{"name":"lab/eval","deadline":"none","models":["a<b"],"accounts":null}`},
		"access value": {access(UserAccessRequest{
			ExtraSources: Set(SourceAccess{SourceTags: []string{"standard"}}), RestrictModels: Set(ModelAccess{All: Ptr(true)}),
		}), users, `{"id":"usr_1","extra_sources":{"source_tags":["standard"]},"restrict_models":{"all":true}}`},
		"access null": {access(UserAccessRequest{RestrictSources: Null[SourceAccess]()}), users, `{"id":"usr_1","restrict_sources":null}`},
		"access empty value": {
			access(UserAccessRequest{ExtraModels: Set(ModelAccess{Models: []string{}})}), users, `{"id":"usr_1","extra_models":{"models":[]}}`,
		},
		"group rename":        {group(UpdateGroupRequest{NewName: Ptr("science")}), groups, `{"name":"research","new_name":"science"}`},
		"group empty members": {group(UpdateGroupRequest{Members: []string{}}), groups, `{"name":"research","members":[]}`},
		"group empty text":    {group(UpdateGroupRequest{Description: Ptr("")}), groups, `{"name":"research","description":""}`},
		"new project":         {create(ProjectSettingsRequest{Name: "n"}), "/admin/v1/projects/create", `{"name":"n"}`},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			wantFailure(t, test.call(), ErrAdmin, 1)
			if target != test.target || !sameJSON(t, []byte(body), []byte(test.body)) {
				t.Errorf("sent %s %s", target, body)
			}
		})
	}
}

func TestInvalidTeamArgumentsSendNothing(t *testing.T) {
	var requests atomic.Int64
	client := newTestClient(t, counted(&requests, answerWith("{}")), Options{})
	const broken = "a\xffb"
	ctx, admin := t.Context(), client.Admin
	project := func(request UpdateProjectRequest) error { _, err := admin.UpdateProject(ctx, request); return err }
	access := func(request UserAccessRequest) error { _, err := admin.ChangeUserAccess(ctx, request); return err }
	group := func(request UpdateGroupRequest) error { _, err := admin.UpdateGroup(ctx, request); return err }
	grant := func(request ProjectMemberRequest) error { _, err := admin.GrantProjectMember(ctx, request); return err }
	revoke := func(request ProjectMemberRequest) error {
		_, err := admin.RevokeProjectMember(ctx, request)
		return err
	}
	calls := map[string]func() error{
		"project without changes": func() error { return project(UpdateProjectRequest{Name: "a"}) },
		"project without name":    func() error { return project(UpdateProjectRequest{Policy: Null[string]()}) },
		"project nil list":        func() error { return project(UpdateProjectRequest{Name: "a", Models: Set([]string(nil))}) },
		"project not UTF-8":       func() error { return project(UpdateProjectRequest{Name: "a", Policy: Set(broken)}) },
		"project list not UTF-8":  func() error { return project(UpdateProjectRequest{Name: "a", Models: Set([]string{broken})}) },
		"access without changes":  func() error { return access(UserAccessRequest{ID: "a"}) },
		"access without id":       func() error { return access(UserAccessRequest{ExtraModels: Null[ModelAccess]()}) },
		"access not UTF-8": func() error {
			return access(UserAccessRequest{ID: "a", ExtraSources: Set(SourceAccess{Accounts: []string{broken}})})
		},
		"group without changes":  func() error { return group(UpdateGroupRequest{Name: "a"}) },
		"group without name":     func() error { return group(UpdateGroupRequest{Description: Ptr("")}) },
		"grant without user":     func() error { return grant(ProjectMemberRequest{Project: "a"}) },
		"revoke without project": func() error { return revoke(ProjectMemberRequest{UserID: "a"}) },
		"empty project name":     func() error { _, err := admin.TeamProject(ctx, ""); return err },
		"empty user id":          func() error { _, err := admin.TeamUser(ctx, ""); return err },
		"empty own project name": func() error { _, err := admin.MyProject(ctx, ""); return err },
		"own call id not UTF-8":  func() error { _, err := admin.MyCall(ctx, broken); return err },
		"empty own key id":       func() error { _, err := admin.DisableMyKey(ctx, ""); return err },
		"owner not UTF-8":        func() error { _, err := admin.TeamKeys(ctx, &TeamKeysParams{Owner: Ptr(broken)}); return err },
	}
	for name, call := range calls {
		wantInvalid(t, name, call())
	}
	if requests.Load() != 0 {
		t.Fatalf("%d requests were sent", requests.Load())
	}
	if err := project(UpdateProjectRequest{Name: "a", Models: Set([]string(nil))}); !errors.Is(err, errNilValue) {
		t.Errorf("the nil list gives no hint: %v", err)
	}
}

func TestProjectNamesAreOnePathSegment(t *testing.T) {
	target := ""
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		target = r.RequestURI
		w.WriteHeader(http.StatusNotFound)
	}, Options{})
	for name, segment := range map[string]string{
		"lab/eval": "lab%2Feval", "~alice": "~alice", "..": "%2E%2E", "a b?c#d%2F": "a%20b%3Fc%23d%252F", "实验": "%E5%AE%9E%E9%AA%8C",
	} {
		_, err := client.Admin.TeamProject(t.Context(), name)
		wantFailure(t, err, ErrAdmin, 1)
		if target != "/admin/v1/projects/"+segment {
			t.Errorf("%s: sent %s", name, target)
		}
		_, err = client.Admin.MyProject(t.Context(), name)
		wantFailure(t, err, ErrAdmin, 1)
		if target != "/admin/v1/my/projects/"+segment {
			t.Errorf("%s: sent %s", name, target)
		}
	}
}

func everyFilter[T any](t *testing.T, count int) *T {
	t.Helper()
	result := new(T)
	fields := reflect.ValueOf(result).Elem()
	if fields.NumField() != count {
		t.Fatalf("%T has %d parameters, want %d", result, fields.NumField(), count)
	}
	for index := range count {
		value := reflect.New(fields.Field(index).Type().Elem())
		if value.Elem().Kind() == reflect.String {
			value.Elem().SetString("a/b &c")
		}
		fields.Field(index).Set(value)
	}
	return result
}

func TestEveryOwnCallFilterIsSent(t *testing.T) {
	var sent *url.URL
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.URL
		w.WriteHeader(http.StatusBadRequest)
	}, Options{})
	check := func(name string, filter any, err error) {
		t.Helper()
		wantFailure(t, err, ErrAdmin, 1)
		query, fields := sent.Query(), reflect.ValueOf(filter).Elem()
		if len(query) != fields.NumField() {
			t.Errorf("%s: sent %s", name, sent.RawQuery)
		}
		for index := range fields.NumField() {
			parameter, _ := jsonName(fields.Type().Field(index))
			want := map[reflect.Kind]string{reflect.String: "a/b &c", reflect.Int64: "0", reflect.Bool: "false"}[fields.Field(index).Elem().Kind()]
			if got := query[parameter]; len(got) != 1 || got[0] != want {
				t.Errorf("%s: %s is %q, want %q", name, parameter, got, want)
			}
		}
	}
	calls := everyFilter[MyCallsParams](t, 42)
	_, err := client.Admin.MyCalls(t.Context(), calls)
	check("my_calls", calls, err)
	stats := everyFilter[MyCallsStatsParams](t, 37)
	_, err = client.Admin.MyCallsStats(t.Context(), stats)
	check("my_calls_stats", stats, err)
	for name, read := range map[string]func() error{
		"my_calls":  func() error { _, err := client.Admin.MyCalls(t.Context(), nil); return err },
		"team_keys": func() error { _, err := client.Admin.TeamKeys(t.Context(), nil); return err },
		"my_keys":   func() error { _, err := client.Admin.MyKeys(t.Context(), &MyKeysParams{}); return err },
	} {
		wantFailure(t, read(), ErrAdmin, 1)
		if sent.RawQuery != "" {
			t.Errorf("%s without a filter: sent %s", name, sent.RawQuery)
		}
	}
}

func TestUnknownTeamValuesAreKept(t *testing.T) {
	const answer = `{"id":"k","name":"n","prefix":"p","owner_id":"u","owner_username":"o","parent_id":null,"origin":"brand_new",` +
		`"bound_project":null,"projects":[],"no_project":"brand_new","model_access":null,"source_access":{"all":false,"brand_new":1},` +
		`"allowed_cidrs":[],"status":"brand_new","created_at":"c","updated_at":"u","expires_at":null,"archived_at":null}`
	client := newTestClient(t, answerWith(answer), Options{})
	key, err := client.Admin.TeamKey(t.Context(), "k")
	if err != nil {
		t.Fatal(err)
	}
	if key.Status != "brand_new" || key.Origin != "brand_new" || *key.NoProject != "brand_new" || *key.SourceAccess.All {
		t.Errorf("got %+v", key)
	}
	if !strings.Contains(string(key.Raw), `"brand_new":1`) {
		t.Errorf("Raw is %s", key.Raw)
	}
}

func TestBudgetWeightsStayText(t *testing.T) {
	const terms = `{"snapshot_at":"s","currency":null,"display_currency":null,"display_rate":null,"display_rate_source":null,` +
		`"display_rate_at":null,"display_rate_stale":null,"timezone":"UTC","unpriced":"brand_new","own":[],"shared":[],` +
		`"token_weights":{"input":"1","output":%s,"cache_read":"0.1","cache_write":"1.25","cache_write_1h":"2"}}`
	client := newTestClient(t, answerWith(fmt.Sprintf(terms, `"5.125"`)), Options{})
	budgets, err := client.Admin.MyBudgets(t.Context())
	if err != nil || budgets.TokenWeights.Output != "5.125" || budgets.Unpriced != "brand_new" {
		t.Fatalf("got %+v, %v", budgets, err)
	}
	client = newTestClient(t, answerWith(fmt.Sprintf(terms, "5.125")), Options{})
	_, err = client.Admin.MyBudgets(t.Context())
	wantFailure(t, err, ErrResponseFormat, 1)
}

func TestOptionalReadsBack(t *testing.T) {
	const body = `{"max_concurrency":4,"models":["m"],"name":"n","policy":null}`
	var request UpdateProjectRequest
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	if !request.Deadline.IsZero() || request.Policy.IsZero() || request.Models.IsZero() {
		t.Errorf("got %+v", request)
	}
	if encoded, err := json.Marshal(request); err != nil || string(encoded) != body {
		t.Errorf("got %s, %v", encoded, err)
	}
	if err := json.Unmarshal([]byte(`{"policy":1}`), &request); err == nil {
		t.Error("a wrong type was accepted")
	}
}

func TestRealGatewayTeam(t *testing.T) {
	running := startGateway(t)
	cookies := running.signIn(t)
	client, err := New(running.address, Options{AdminToken: running.issueToken(t, cookies), Deadline: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, admin := t.Context(), client.Admin
	capabilities, err := admin.Capabilities(ctx)
	if err != nil || !capabilities.Features.Team {
		t.Fatalf("the capabilities: %+v, %v", capabilities, err)
	}
	users, err := admin.TeamUsers(ctx)
	if err != nil || len(users.Users) != 1 || users.Users[0].Username != adminName {
		t.Fatalf("the users: %+v, %v", users, err)
	}
	user := users.Users[0].ID

	checkRealProject(t, admin, user)
	checkRealGroup(t, admin, user)

	changed, err := admin.ChangeUserAccess(ctx, UserAccessRequest{ID: user, RestrictModels: Set(ModelAccess{Models: []string{"m"}})})
	if err != nil || changed.RestrictModels == nil || changed.RestrictSources != nil {
		t.Errorf("restrict the models: %+v, %v", changed, err)
	}
	changed, err = admin.ChangeUserAccess(ctx, UserAccessRequest{ID: user, RestrictModels: Null[ModelAccess]()})
	if err != nil || changed.RestrictModels != nil {
		t.Errorf("remove the restriction: %+v, %v", changed, err)
	}
	_, err = admin.DisableUser(ctx, user)
	if failure := wantFailure(t, err, ErrAdmin, 1); failure.Code != "last_admin_protected" {
		t.Errorf("disable the last administrator: %+v", failure)
	}

	var issued map[string]any
	running.browser(t, "/admin/v1/my/keys", cookies, map[string]string{"name": "laptop"}, &issued)
	keys, err := admin.MyKeys(ctx, nil)
	if err != nil || len(keys.Keys) != 1 || keys.Keys[0].Name != "laptop" {
		t.Fatalf("the keys: %+v, %v", keys, err)
	}
	key := keys.Keys[0].ID
	if disabled, err := admin.DisableMyKey(ctx, key); err != nil || disabled.Result != "disabled" {
		t.Errorf("disable the key: %+v, %v", disabled, err)
	}
	if active, err := admin.TeamKeys(ctx, &TeamKeysParams{Owner: &user}); err != nil || len(active.Keys) != 0 {
		t.Errorf("the active keys: %+v, %v", active, err)
	}
	archived, err := admin.TeamKeys(ctx, &TeamKeysParams{Owner: &user, IncludeArchived: Ptr(true)})
	if err != nil || len(archived.Keys) != 1 || archived.Keys[0].ID != key {
		t.Errorf("the archived keys: %+v, %v", archived, err)
	}
	if stored, err := admin.TeamKey(ctx, key); err != nil || stored.Status != "disabled" {
		t.Errorf("the key: %+v, %v", stored, err)
	}
	if own, err := admin.MyKey(ctx, key); err != nil || own.ArchivedAt == nil {
		t.Errorf("the own key: %+v, %v", own, err)
	}
	if again, err := admin.DisableKey(ctx, key); err != nil || again.ID != key {
		t.Errorf("disable the key again: %+v, %v", again, err)
	}

	for name, read := range map[string]func() error{
		"my_sources":  func() error { _, err := admin.MySources(ctx); return err },
		"my_projects": func() error { _, err := admin.MyProjects(ctx); return err },
		"my_calls":    func() error { _, err := admin.MyCalls(ctx, &MyCallsParams{Limit: Ptr(int64(1))}); return err },
		"my_calls_stats": func() error {
			_, err := admin.MyCallsStats(ctx, &MyCallsStatsParams{Dimension: Ptr("model")})
			return err
		},
		"team_user": func() error { _, err := admin.TeamUser(ctx, user); return err },
	} {
		eventually(t, name, func() bool { return read() == nil })
	}
	_, err = admin.MyCall(ctx, "1")
	if failure := wantFailure(t, err, ErrAdmin, 1); failure.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown call: %+v", failure)
	}
}

func checkRealProject(t *testing.T, admin *Admin, user string) {
	t.Helper()
	const name = "lab/eval"
	ctx := t.Context()
	created, err := admin.CreateProject(ctx, ProjectSettingsRequest{Name: name, Deadline: Ptr("90s"), MaxConcurrency: Ptr(int64(2))})
	if err != nil || created.Origin != "store" || *created.MaxConcurrency != 2 {
		t.Fatalf("create the project: %+v, %v", created, err)
	}
	updated, err := admin.UpdateProject(ctx, UpdateProjectRequest{
		Name: name, Deadline: Null[string](), Models: Set([]string{"m"}),
	})
	if err != nil || updated.Deadline != nil || len(updated.Models) != 1 || *updated.MaxConcurrency != 2 {
		t.Fatalf("update the project: %+v, %v", updated, err)
	}
	membership := ProjectMemberRequest{Project: name, UserID: user}
	if granted, err := admin.GrantProjectMember(ctx, membership); err != nil || granted.Result != "granted" {
		t.Errorf("grant the membership: %+v, %v", granted, err)
	}
	if project, err := admin.TeamProject(ctx, name); err != nil || project.Name != name || len(project.Members) != 1 {
		t.Errorf("the project: %+v, %v", project, err)
	}
	if own, err := admin.MyProject(ctx, name); err != nil || own.Name != name {
		t.Errorf("the own project: %+v, %v", own, err)
	}
	if projects, err := admin.TeamProjects(ctx); err != nil || len(projects.Projects) != 3 {
		t.Errorf("the projects: %+v, %v", projects, err)
	}
	if revoked, err := admin.RevokeProjectMember(ctx, membership); err != nil || revoked.Result != "revoked" {
		t.Errorf("revoke the membership: %+v, %v", revoked, err)
	}
	if deleted, err := admin.DeleteProject(ctx, name); err != nil || deleted.Result != "deleted" {
		t.Errorf("delete the project: %+v, %v", deleted, err)
	}
	_, err = admin.DeleteProject(ctx, "smoke")
	if failure := wantFailure(t, err, ErrAdmin, 1); failure.Code != "config_read_only" {
		t.Errorf("delete a project of the configuration file: %+v", failure)
	}
}

func checkRealGroup(t *testing.T, admin *Admin, user string) {
	t.Helper()
	ctx := t.Context()
	created, err := admin.CreateGroup(ctx, CreateGroupRequest{
		Name: "research", Members: []string{user}, SourceAccess: &SourceAccess{SourceTags: []string{"standard"}},
	})
	if err != nil || len(created.Members) != 1 || !*created.ModelAccess.All {
		t.Fatalf("create the group: %+v, %v", created, err)
	}
	updated, err := admin.UpdateGroup(ctx, UpdateGroupRequest{Name: "research", NewName: Ptr("science"), Members: []string{}})
	if err != nil || updated.Name != "science" || len(updated.Members) != 0 || len(updated.SourceAccess.SourceTags) != 1 {
		t.Fatalf("update the group: %+v, %v", updated, err)
	}
	if group, err := admin.TeamGroup(ctx, "science"); err != nil || group.Name != "science" {
		t.Errorf("the group: %+v, %v", group, err)
	}
	if deleted, err := admin.DeleteGroup(ctx, "science"); err != nil || deleted.Result != "deleted" {
		t.Errorf("delete the group: %+v, %v", deleted, err)
	}
	if groups, err := admin.TeamGroups(ctx); err != nil || len(groups.Groups) != 0 {
		t.Errorf("the groups: %+v, %v", groups, err)
	}
}
