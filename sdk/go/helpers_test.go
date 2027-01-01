package godwit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

const (
	testAPIKey     = "test-api-key"
	testAdminToken = "gwa_test-admin-token"
	repository     = "../.."
	contractFile   = "../../api/admin/openapi.yaml"
	nullText       = "null"
)

func goCommand() string {
	if command := os.Getenv("GO"); command != "" {
		return command
	}
	return "go"
}

func buildBinary(t *testing.T, directory, target string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "binary")
	command := exec.Command(goCommand(), "build", "-o", binary, target)
	command.Dir = directory
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", target, err, output)
	}
	return binary
}

type process struct {
	input  io.WriteCloser
	output *bufio.Reader
}

func startProcess(t *testing.T, binary string, args ...string) *process {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = input.Close()
		timer := time.AfterFunc(30*time.Second, func() { _ = command.Process.Kill() })
		defer timer.Stop()
		if err := command.Wait(); err != nil {
			t.Errorf("%s: %v", filepath.Base(binary), err)
		}
	})
	return &process{input: input, output: bufio.NewReader(output)}
}

func (p *process) readLine(t *testing.T, target any) {
	t.Helper()
	line, err := p.output.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(line, target); err != nil {
		t.Fatalf("%v: %s", err, line)
	}
}

func readAll[T any](t *testing.T, pattern string) []T {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		t.Fatalf("no files match %s: %v", pattern, err)
	}
	items := make([]T, len(paths))
	for index, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(content, &items[index]); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return items
}

func newTestClient(t *testing.T, handler http.HandlerFunc, opts Options) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	opts.APIKey, opts.AdminToken = testAPIKey, testAdminToken
	client, err := New(server.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	client.timing.sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return client
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &logs
}

func sameJSON(t *testing.T, left, right []byte) bool {
	t.Helper()
	parse := func(content []byte) any {
		decoder := json.NewDecoder(bytes.NewReader(content))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			t.Fatalf("%v: %s", err, content)
		}
		return value
	}
	return reflect.DeepEqual(parse(left), parse(right))
}

type arguments map[string]any

func (a arguments) text(name string) string {
	value, _ := a[name].(string)
	return value
}

func (a arguments) optional(name string) *string {
	value, present := a[name].(string)
	if !present {
		return nil
	}
	return &value
}

func (a arguments) object(name string) map[string]any {
	value, _ := a[name].(map[string]any)
	return value
}

func (a arguments) deadline() (*time.Duration, error) {
	seconds, present := a["deadline_s"].(float64)
	if !present {
		return nil, nil //nolint:nilnil
	}
	deadline, err := Seconds(seconds)
	return &deadline, err
}

func filter[T any](t *testing.T, values map[string]any) *T {
	t.Helper()
	result := new(T)
	target := reflect.ValueOf(result).Elem()
	left := len(values)
	for index := range target.NumField() {
		name, _ := jsonName(target.Type().Field(index))
		value, present := values[name]
		if !present {
			continue
		}
		left--
		text := fmt.Sprint(value)
		field := reflect.New(target.Field(index).Type().Elem())
		var err error
		switch field.Elem().Kind() {
		case reflect.Int64:
			var number int64
			number, err = strconv.ParseInt(text, 10, 64)
			field.Elem().SetInt(number)
		case reflect.Bool:
			var truth bool
			truth, err = strconv.ParseBool(text)
			field.Elem().SetBool(truth)
		default:
			field.Elem().SetString(text)
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		target.Field(index).Set(field)
	}
	if left != 0 {
		t.Fatalf("unknown filter among %v", values)
	}
	return result
}

func requestFrom[T any](t *testing.T, args arguments) T {
	t.Helper()
	fields := maps.Clone(args)
	delete(fields, "query")
	content, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var request T
	if err := decoder.Decode(&request); err != nil {
		t.Fatal(err)
	}
	return request
}

func loginRequest(t *testing.T, args arguments) CodexLoginRequest {
	t.Helper()
	request := CodexLoginRequest{Account: args.text("account"), Proxy: args.optional("proxy"), Settings: args.object("settings")}
	if value, present := args["auto_models"].(bool); present {
		request.AutoModels = &value
	}
	if values, present := args["exclude_models"].([]any); present {
		request.ExcludeModels = []string{}
		for _, value := range values {
			request.ExcludeModels = append(request.ExcludeModels, value.(string))
		}
	}
	if values, present := args["models"].([]any); present {
		request.Models = []CodexLoginModel{}
		for _, value := range values {
			switch model := value.(type) {
			case string:
				request.Models = append(request.Models, CodexLoginModel{Name: model})
			case map[string]any:
				alias, _ := model["alias"].(string)
				request.Models = append(request.Models, CodexLoginModel{Name: model["name"].(string), Alias: alias})
			}
		}
	}
	return request
}

func invokeModel(ctx context.Context, client *Client, operation string, args arguments) (any, error) {
	deadline, err := args.deadline()
	if err != nil {
		return nil, err
	}
	project, policy := args.optional("project"), args.optional("policy")
	if operation == "systemone" {
		return client.SystemOne(ctx, SystemOneRequest{
			Model: args.text("model"), State: args["state"], Questions: args["questions"],
			Project: project, Policy: policy, Deadline: deadline,
		})
	}
	request := ChatRequest{
		Model: args.text("model"), Extra: args.object("params"), Project: project, Policy: policy, Deadline: deadline,
	}
	for _, value := range args["messages"].([]any) {
		message := Message{Extra: map[string]any{}}
		for name, field := range value.(map[string]any) {
			switch name {
			case "role":
				message.Role = field.(string)
			case "content":
				message.Content = field
			default:
				message.Extra[name] = field
			}
		}
		request.Messages = append(request.Messages, message)
	}
	return client.Chat(ctx, request)
}

func invoke(t *testing.T, client *Client, operation string, args arguments) (any, error) {
	t.Helper()
	ctx, admin := t.Context(), client.Admin
	account, session, id := args.text("account"), args.text("session"), args.text("id")
	switch operation {
	case "chat", "systemone":
		return invokeModel(ctx, client, operation, args)
	case "account":
		return admin.Account(ctx, id)
	case "accounts":
		return admin.Accounts(ctx)
	case "call_detail":
		return admin.Call(ctx, id)
	case "calls":
		return admin.Calls(ctx, filter[CallsParams](t, args.object("query")))
	case "calls_stats":
		return admin.CallsStats(ctx, filter[CallsStatsParams](t, args.object("query")))
	case "capabilities":
		return admin.Capabilities(ctx)
	case "clear_cooldown":
		return admin.ClearCooldown(ctx, account)
	case "codex_login_cancel":
		return admin.CodexLoginCancel(ctx, session)
	case "codex_login_relogin":
		return admin.CodexLoginRelogin(ctx, account)
	case "codex_login_start":
		return admin.CodexLoginStart(ctx, loginRequest(t, args))
	case "codex_login_status":
		return admin.CodexLoginStatus(ctx, session)
	case "codex_login_wait":
		return admin.CodexLoginWait(ctx, session, time.Duration(args["interval_s"].(float64)*float64(time.Second)))
	case "config":
		return admin.Config(ctx)
	case "counters":
		return admin.Counters(ctx)
	case "create_account":
		return admin.CreateAccount(ctx, CreateAccountRequest{
			Account: account, Definition: args.object("definition"), Preset: args.optional("preset"),
		})
	case "delete_account":
		return admin.DeleteAccount(ctx, account)
	case "event_detail":
		return admin.Event(ctx, id)
	case "events":
		return admin.Events(ctx, filter[EventsParams](t, args.object("query")))
	case "my_tokens":
		return admin.MyTokens(ctx)
	case "plugins":
		return admin.Plugins(ctx)
	case "presets":
		return admin.Presets(ctx)
	case "pricing":
		return admin.Pricing(ctx)
	case "refresh_models":
		return admin.RefreshModels(ctx, account)
	case "reload":
		return admin.Reload(ctx)
	case "reset_breaker":
		return admin.ResetBreaker(ctx, account)
	case "restore":
		return admin.Restore(ctx, account)
	case "revoke_my_token":
		return admin.RevokeMyToken(ctx, id)
	case "status":
		return admin.Status(ctx)
	case "update_account":
		return admin.UpdateAccount(ctx, UpdateAccountRequest{Account: account, Patch: args.object("patch")})
	}
	return invokeTeam(t, client, operation, args)
}

func invokeTeam(t *testing.T, client *Client, operation string, args arguments) (any, error) {
	t.Helper()
	ctx, admin := t.Context(), client.Admin
	id, name, query := args.text("id"), args.text("name"), args.object("query")
	switch operation {
	case "change_user_access":
		return admin.ChangeUserAccess(ctx, requestFrom[UserAccessRequest](t, args))
	case "create_group":
		return admin.CreateGroup(ctx, requestFrom[CreateGroupRequest](t, args))
	case "create_project":
		return admin.CreateProject(ctx, requestFrom[ProjectSettingsRequest](t, args))
	case "delete_group":
		return admin.DeleteGroup(ctx, name)
	case "delete_project":
		return admin.DeleteProject(ctx, name)
	case "disable_key":
		return admin.DisableKey(ctx, id)
	case "disable_user":
		return admin.DisableUser(ctx, id)
	case "grant_project_member":
		return admin.GrantProjectMember(ctx, requestFrom[ProjectMemberRequest](t, args))
	case "revoke_project_member":
		return admin.RevokeProjectMember(ctx, requestFrom[ProjectMemberRequest](t, args))
	case "budgets":
		return admin.Budgets(ctx)
	case "team_group":
		return admin.TeamGroup(ctx, name)
	case "team_groups":
		return admin.TeamGroups(ctx)
	case "team_key":
		return admin.TeamKey(ctx, id)
	case "team_keys":
		return admin.TeamKeys(ctx, filter[TeamKeysParams](t, query))
	case "team_project":
		return admin.TeamProject(ctx, name)
	case "team_projects":
		return admin.TeamProjects(ctx)
	case "team_user":
		return admin.TeamUser(ctx, id)
	case "team_users":
		return admin.TeamUsers(ctx)
	case "update_group":
		return admin.UpdateGroup(ctx, requestFrom[UpdateGroupRequest](t, args))
	case "update_project":
		return admin.UpdateProject(ctx, requestFrom[UpdateProjectRequest](t, args))
	case "disable_my_key":
		return admin.DisableMyKey(ctx, id)
	case "my_budgets":
		return admin.MyBudgets(ctx)
	case "my_call":
		return admin.MyCall(ctx, id)
	case "my_calls":
		return admin.MyCalls(ctx, filter[MyCallsParams](t, query))
	case "my_calls_stats":
		return admin.MyCallsStats(ctx, filter[MyCallsStatsParams](t, query))
	case "my_key":
		return admin.MyKey(ctx, id)
	case "my_keys":
		return admin.MyKeys(ctx, filter[MyKeysParams](t, query))
	case "my_project":
		return admin.MyProject(ctx, name)
	case "my_projects":
		return admin.MyProjects(ctx)
	case "my_sources":
		return admin.MySources(ctx)
	}
	t.Fatalf("unknown operation %s", operation)
	return nil, nil //nolint:nilnil
}

func rawAnswer(result any) json.RawMessage {
	return reflect.ValueOf(result).Elem().FieldByName("Raw").Bytes()
}

func (p *process) wait(t *testing.T) {
	t.Helper()
	if _, err := io.Copy(io.Discard, p.output); err != nil {
		t.Fatal(err)
	}
}
