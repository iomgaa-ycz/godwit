package godwit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

// Admin holds the management methods of a [Client]. They need Options.AdminToken.
//
// Reads are resent like model calls when no complete answer arrived; writes are
// sent once. Values such as statuses and results are plain strings, because a newer
// gateway may send ones this version does not know.
type Admin struct {
	client *Client
}

// String returns a redacted description of the admin client without credentials.
func (a Admin) String() string {
	if a.client == nil {
		return "godwit.Admin()"
	}
	return fmt.Sprintf("godwit.Admin(%s)", a.client.base)
}

// GoString returns a redacted Go-syntax representation of the admin client without credentials.
func (a Admin) GoString() string {
	if a.client == nil {
		return "godwit.Admin{}"
	}
	return fmt.Sprintf("godwit.Admin{base:%q}", a.client.base)
}

type route struct {
	method string
	path   string
	query  any
}

var routes = map[string]route{
	"account":               {method: http.MethodGet, path: "/admin/v1/accounts/{id}"},
	"accounts":              {method: http.MethodGet, path: "/admin/v1/accounts"},
	"budgets":               {method: http.MethodGet, path: "/admin/v1/budgets"},
	"call_detail":           {method: http.MethodGet, path: "/admin/v1/calls/{id}"},
	"calls":                 {method: http.MethodGet, path: "/admin/v1/calls", query: CallsParams{}},
	"calls_stats":           {method: http.MethodGet, path: "/admin/v1/calls/stats", query: CallsStatsParams{}},
	"capabilities":          {method: http.MethodGet, path: "/admin/v1/capabilities"},
	"change_user_access":    {method: http.MethodPost, path: "/admin/v1/users/access"},
	"clear_cooldown":        {method: http.MethodPost, path: "/admin/v1/accounts/clear-cooldown"},
	"codex_login_cancel":    {method: http.MethodPost, path: "/admin/v1/codex/login/cancel"},
	"codex_login_relogin":   {method: http.MethodPost, path: "/admin/v1/codex/login/relogin"},
	"codex_login_start":     {method: http.MethodPost, path: "/admin/v1/codex/login/start"},
	"codex_login_status":    {method: http.MethodPost, path: "/admin/v1/codex/login/status"},
	"config":                {method: http.MethodGet, path: "/admin/v1/config"},
	"counters":              {method: http.MethodGet, path: "/admin/v1/counters"},
	"create_account":        {method: http.MethodPost, path: "/admin/v1/accounts/create"},
	"create_group":          {method: http.MethodPost, path: "/admin/v1/groups/create"},
	"create_project":        {method: http.MethodPost, path: "/admin/v1/projects/create"},
	"delete_account":        {method: http.MethodPost, path: "/admin/v1/accounts/delete"},
	"delete_group":          {method: http.MethodPost, path: "/admin/v1/groups/delete"},
	"delete_project":        {method: http.MethodPost, path: "/admin/v1/projects/delete"},
	"disable_key":           {method: http.MethodPost, path: "/admin/v1/keys/disable"},
	"disable_my_key":        {method: http.MethodPost, path: "/admin/v1/my/keys/disable"},
	"disable_user":          {method: http.MethodPost, path: "/admin/v1/users/disable"},
	"event_detail":          {method: http.MethodGet, path: "/admin/v1/events/{id}"},
	"events":                {method: http.MethodGet, path: "/admin/v1/events", query: EventsParams{}},
	"grant_project_member":  {method: http.MethodPost, path: "/admin/v1/projects/members/grant"},
	"my_budgets":            {method: http.MethodGet, path: "/admin/v1/my/budgets"},
	"my_call":               {method: http.MethodGet, path: "/admin/v1/my/calls/{id}"},
	"my_calls":              {method: http.MethodGet, path: "/admin/v1/my/calls", query: MyCallsParams{}},
	"my_calls_stats":        {method: http.MethodGet, path: "/admin/v1/my/calls/stats", query: MyCallsStatsParams{}},
	"my_key":                {method: http.MethodGet, path: "/admin/v1/my/keys/{id}"},
	"my_keys":               {method: http.MethodGet, path: "/admin/v1/my/keys", query: MyKeysParams{}},
	"my_project":            {method: http.MethodGet, path: "/admin/v1/my/projects/{name}"},
	"my_projects":           {method: http.MethodGet, path: "/admin/v1/my/projects"},
	"my_sources":            {method: http.MethodGet, path: "/admin/v1/my/sources"},
	"my_tokens":             {method: http.MethodGet, path: "/admin/v1/my/tokens"},
	"plugins":               {method: http.MethodGet, path: "/admin/v1/plugins"},
	"presets":               {method: http.MethodGet, path: "/admin/v1/presets"},
	"pricing":               {method: http.MethodGet, path: "/admin/v1/pricing"},
	"refresh_models":        {method: http.MethodPost, path: "/admin/v1/accounts/refresh-models"},
	"reload":                {method: http.MethodPost, path: "/admin/v1/reload"},
	"reset_breaker":         {method: http.MethodPost, path: "/admin/v1/accounts/reset-breaker"},
	"restore":               {method: http.MethodPost, path: "/admin/v1/accounts/restore"},
	"revoke_my_token":       {method: http.MethodPost, path: "/admin/v1/my/tokens/revoke"},
	"revoke_project_member": {method: http.MethodPost, path: "/admin/v1/projects/members/revoke"},
	"status":                {method: http.MethodGet, path: "/admin/v1/status"},
	"team_group":            {method: http.MethodGet, path: "/admin/v1/groups/{name}"},
	"team_groups":           {method: http.MethodGet, path: "/admin/v1/groups"},
	"team_key":              {method: http.MethodGet, path: "/admin/v1/keys/{id}"},
	"team_keys":             {method: http.MethodGet, path: "/admin/v1/keys", query: TeamKeysParams{}},
	"team_project":          {method: http.MethodGet, path: "/admin/v1/projects/{name}"},
	"team_projects":         {method: http.MethodGet, path: "/admin/v1/projects"},
	"team_user":             {method: http.MethodGet, path: "/admin/v1/users/{id}"},
	"team_users":            {method: http.MethodGet, path: "/admin/v1/users"},
	"update_account":        {method: http.MethodPost, path: "/admin/v1/accounts/update"},
	"update_group":          {method: http.MethodPost, path: "/admin/v1/groups/update"},
	"update_project":        {method: http.MethodPost, path: "/admin/v1/projects/update"},
}

// Accounts lists every account with its current state.
func (a *Admin) Accounts(ctx context.Context) (*Accounts, error) {
	return read[Accounts](ctx, a, "accounts", nil)
}

// Account returns one account in detail.
func (a *Admin) Account(ctx context.Context, id string) (*AccountDetail, error) {
	return readOne[AccountDetail](ctx, a, "account", id)
}

// Calls lists calls. A nil filter means the defaults of the gateway.
func (a *Admin) Calls(ctx context.Context, filter *CallsParams) (*CallsAnswer, error) {
	return read[CallsAnswer](ctx, a, "calls", filter)
}

// CallsStats returns statistics about calls. A nil filter means the defaults of the
// gateway.
func (a *Admin) CallsStats(ctx context.Context, filter *CallsStatsParams) (*CallsStatsAnswer, error) {
	return read[CallsStatsAnswer](ctx, a, "calls_stats", filter)
}

// Call returns one call in detail. The id is a call id, alone or followed by @ and
// the start time of the process that made the call.
func (a *Admin) Call(ctx context.Context, id string) (*CallDetail, error) {
	return readOne[CallDetail](ctx, a, "call_detail", id)
}

// Events lists events of the account pool. A nil filter means the defaults of the
// gateway.
func (a *Admin) Events(ctx context.Context, filter *EventsParams) (*EventsAnswer, error) {
	return read[EventsAnswer](ctx, a, "events", filter)
}

// Event returns one event in detail.
func (a *Admin) Event(ctx context.Context, id string) (*EventDetail, error) {
	return readOne[EventDetail](ctx, a, "event_detail", id)
}

// Counters returns the event counters of the plugins and host components.
func (a *Admin) Counters(ctx context.Context) (*Counters, error) {
	return read[Counters](ctx, a, "counters", nil)
}

// Status returns the state of the gateway process.
func (a *Admin) Status(ctx context.Context) (*Status, error) {
	return read[Status](ctx, a, "status", nil)
}

// Config returns the configuration in force, without secrets.
func (a *Admin) Config(ctx context.Context) (*Config, error) {
	return read[Config](ctx, a, "config", nil)
}

// Plugins lists the plugins by slot.
func (a *Admin) Plugins(ctx context.Context) (*Plugins, error) {
	return read[Plugins](ctx, a, "plugins", nil)
}

// Pricing returns the price table in force, its exchange rates and the state of the cost log.
func (a *Admin) Pricing(ctx context.Context) (*Pricing, error) {
	return read[Pricing](ctx, a, "pricing", nil)
}

// Capabilities tells what the current credential may use.
func (a *Admin) Capabilities(ctx context.Context) (*Capabilities, error) {
	return read[Capabilities](ctx, a, "capabilities", nil)
}

// MyTokens lists the management tokens of the current user.
func (a *Admin) MyTokens(ctx context.Context) (*MyTokensAnswer, error) {
	return read[MyTokensAnswer](ctx, a, "my_tokens", nil)
}

// RevokeMyToken revokes one management token of the current user.
func (a *Admin) RevokeMyToken(ctx context.Context, id string) (*RevokeMyTokenResult, error) {
	return write[RevokeMyTokenResult](ctx, a, "revoke_my_token", named{"id", id}, nil)
}

// ClearCooldown ends the cooldowns of an account.
func (a *Admin) ClearCooldown(ctx context.Context, account string) (*ClearCooldown, error) {
	return write[ClearCooldown](ctx, a, "clear_cooldown", named{"account", account}, nil)
}

// ResetBreaker lets the next call given to an account try it when its breaker is open.
// The breaker closes only after that call succeeds. [ResetBreaker.Reset] is false when
// the breaker was not open.
func (a *Admin) ResetBreaker(ctx context.Context, account string) (*ResetBreaker, error) {
	return write[ResetBreaker](ctx, a, "reset_breaker", named{"account", account}, nil)
}

// Restore asks the upstream to restore the quota of an account. An answer does not
// mean success: see [Restore.Restored].
func (a *Admin) Restore(ctx context.Context, account string) (*Restore, error) {
	return write[Restore](ctx, a, "restore", named{"account", account}, nil)
}

// RefreshModels asks the upstream of an account for its models.
func (a *Admin) RefreshModels(ctx context.Context, account string) (*RefreshModels, error) {
	return write[RefreshModels](ctx, a, "refresh_models", named{"account", account}, nil)
}

// Presets lists the account presets.
func (a *Admin) Presets(ctx context.Context) (*Presets, error) {
	return read[Presets](ctx, a, "presets", nil)
}

// CreateAccount writes a new account file and loads it.
func (a *Admin) CreateAccount(ctx context.Context, request CreateAccountRequest) (*WriteResult, error) {
	if request.Definition == nil {
		return nil, argumentError("Definition is required")
	}
	return write[WriteResult](ctx, a, "create_account", named{"account", request.Account}, request)
}

// UpdateAccount changes fields of an account file and loads it. A nil value in
// Patch removes the field.
func (a *Admin) UpdateAccount(ctx context.Context, request UpdateAccountRequest) (*WriteResult, error) {
	if request.Patch == nil {
		return nil, argumentError("Patch is required")
	}
	return write[WriteResult](ctx, a, "update_account", named{"account", request.Account}, request)
}

// DeleteAccount removes an account file.
func (a *Admin) DeleteAccount(ctx context.Context, account string) (*WriteResult, error) {
	return write[WriteResult](ctx, a, "delete_account", named{"account", account}, nil)
}

// Reload loads the configuration and the account files again. An answer does not
// mean every source was applied: see [Reload.OK].
func (a *Admin) Reload(ctx context.Context) (*Reload, error) {
	return admin[Reload](ctx, a, "reload", routes["reload"].path, nil)
}

// CodexLoginStart starts a device login that creates a Codex account.
func (a *Admin) CodexLoginStart(ctx context.Context, request CodexLoginRequest) (*CodexLoginStarted, error) {
	for _, model := range request.Models {
		if model.Name == "" || !utf8.ValidString(model.Name) || !utf8.ValidString(model.Alias) {
			return nil, argumentError("a model needs a name in valid UTF-8")
		}
	}
	return write[CodexLoginStarted](ctx, a, "codex_login_start", named{"account", request.Account}, request)
}

// CodexLoginRelogin starts a device login that renews an existing Codex account.
func (a *Admin) CodexLoginRelogin(ctx context.Context, account string) (*CodexLoginStarted, error) {
	return write[CodexLoginStarted](ctx, a, "codex_login_relogin", named{"account", account}, nil)
}

// CodexLoginStatus returns the state of a device login.
func (a *Admin) CodexLoginStatus(ctx context.Context, session string) (*CodexLoginStatus, error) {
	return write[CodexLoginStatus](ctx, a, "codex_login_status", named{"session", session}, nil)
}

// CodexLoginCancel cancels a device login.
func (a *Admin) CodexLoginCancel(ctx context.Context, session string) (*CodexLoginStatus, error) {
	return write[CodexLoginStatus](ctx, a, "codex_login_cancel", named{"session", session}, nil)
}

// CodexLoginWait asks for the state of a device login every interval until it has
// ended. Use the context to limit the wait. The login may have ended without
// success: check Status.
func (a *Admin) CodexLoginWait(ctx context.Context, session string, interval time.Duration) (*CodexLoginStatus, error) {
	if interval <= 0 {
		return nil, argumentError("the interval must be positive")
	}
	for {
		status, err := a.CodexLoginStatus(ctx, session)
		if err != nil || status.Terminal() {
			return status, err
		}
		if err := a.client.timing.sleep(ctx, interval); err != nil {
			return nil, a.client.transportError(ctx, a.client.redactor, 0, err)
		}
	}
}

type named struct {
	name  string
	value string
}

func read[T any](ctx context.Context, a *Admin, operation string, filter any) (*T, error) {
	target := routes[operation].path
	if filter != nil {
		query, err := encodeQuery(filter)
		if err != nil {
			return nil, err
		}
		if query != "" {
			target += "?" + query
		}
	}
	return admin[T](ctx, a, operation, target, nil)
}

func readOne[T any](ctx context.Context, a *Admin, operation, value string) (*T, error) {
	prefix, parameter, _ := strings.Cut(routes[operation].path, "{")
	if value == "" || !utf8.ValidString(value) {
		return nil, argumentError("%s must be non-empty valid UTF-8", strings.TrimSuffix(parameter, "}"))
	}
	return admin[T](ctx, a, operation, prefix+pathSegment(value), nil)
}

func write[T any](ctx context.Context, a *Admin, operation string, key named, body any) (*T, error) {
	if key.value == "" {
		return nil, argumentError("%s is required", key.name)
	}
	if body == nil {
		body = map[string]string{key.name: key.value}
	}
	encoded, err := encodeBody(body)
	if err != nil {
		return nil, err
	}
	return admin[T](ctx, a, operation, routes[operation].path, encoded)
}

func admin[T any](ctx context.Context, a *Admin, operation, target string, body []byte) (*T, error) {
	c := a.client
	token := c.adminToken.value()
	if token == "" {
		return nil, argumentError("Options.AdminToken is required for management calls")
	}
	call := &request{
		operation: operation,
		method:    routes[operation].method,
		target:    target,
		headers:   http.Header{"Authorization": {"Bearer " + token}},
		body:      body,
		limit:     c.timing.adminLimit,
		resend:    routes[operation].method == http.MethodGet,
		redactor:  c.redactor.with(accountSecrets(body)),
	}
	got, attempts, err := c.send(ctx, call)
	if err != nil {
		return nil, err
	}
	if !got.success() {
		failure := adminError(got, call.redactor)
		failure.Attempts = attempts
		return nil, failure
	}
	result := new(T)
	if err := decodeBody(got.body, result); err != nil {
		return nil, formatError(got, call.redactor, attempts, err)
	}
	return result, nil
}

func change[T any](ctx context.Context, a *Admin, operation string, key named, request, settings any) (*T, error) {
	if reflect.ValueOf(settings).IsZero() {
		return nil, argumentError("at least one field besides %s must be set", key.name)
	}
	return write[T](ctx, a, operation, key, request)
}

func pathSegment(id string) string {
	if id == "." || id == ".." {
		return strings.ReplaceAll(id, ".", "%2E")
	}
	return url.PathEscape(id)
}

func encodeQuery(filter any) (string, error) {
	fields := reflect.ValueOf(filter)
	if fields.IsNil() {
		return "", nil
	}
	fields = fields.Elem()
	query := url.Values{}
	for index := range fields.NumField() {
		value := fields.Field(index)
		if value.IsNil() {
			continue
		}
		name, _ := jsonName(fields.Type().Field(index))
		if !validText(value) {
			return "", argumentError("%s must be valid UTF-8", name)
		}
		query.Set(name, fmt.Sprint(value.Elem().Interface()))
	}
	return query.Encode(), nil
}

func accountSecrets(body []byte) []string {
	var fields map[string]any
	if json.Unmarshal(body, &fields) != nil {
		return nil
	}
	var secrets []string
	collect := func(values map[string]any, names ...string) {
		for key, value := range values {
			text, ok := value.(string)
			for _, name := range names {
				if ok && text != "" && strings.EqualFold(key, name) {
					secrets = append(secrets, text)
				}
			}
		}
	}
	collect(fields, "proxy")
	for _, name := range []string{"definition", "patch"} {
		if values, ok := fields[name].(map[string]any); ok {
			collect(values, "credential", "proxy")
		}
	}
	return secrets
}
