package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/api/admin"
)

const (
	faultResetBeforeResponse = "reset_before_response"
	faultCloseBeforeResponse = "close_before_response"
	faultTornHeaders         = "torn_headers"
	faultTornBody            = "torn_body"
	faultResetBody           = "reset_body"
	faultTornChunk           = "torn_chunk"

	loginWait = "codex_login_wait"
	baseKind  = "GodwitError"
)

var (
	headerFaults = []string{faultResetBeforeResponse, faultCloseBeforeResponse, faultTornHeaders}
	bodyFaults   = []string{faultTornBody, faultResetBody, faultTornChunk}

	parentKinds = map[string]string{
		"GatewayUnavailableError": baseKind,
		"CallDeadlineExceeded":    baseKind,
		"ResultInvalidError":      baseKind,
		"GatewayInternalError":    baseKind,
		"AuthenticationError":     baseKind,
		"PermissionDeniedError":   baseKind,
		"RequestRejectedError":    baseKind,
		"ModelNotFoundError":      "RequestRejectedError",
		"ProjectFullError":        "RequestRejectedError",
		"BudgetExceededError":     "RequestRejectedError",
		"GodwitTransportError":    baseKind,
		"ResponseFormatError":     baseKind,
		"AdminError":              baseKind,
		baseKind:                  "",
	}

	identityKeys = []string{"call_id", "policy", "gateway_model", "upstream_model", "account", "upstream_request_id"}
	loginKeys    = []string{"status", "terminal", "plan_type", "error"}
	resultKeys   = map[string][]string{
		"chat":               append([]string{"text", "finish_reason", "input_tokens", "output_tokens", "cache_read_tokens", "model"}, identityKeys...),
		"systemone":          append([]string{"input_tokens", "output_tokens"}, identityKeys...),
		"restore":            {"restored"},
		"reload":             {"ok", "skipped"},
		"revoke_my_token":    {"revoked"},
		"codex_login_status": loginKeys,
		"codex_login_cancel": loginKeys,
		loginWait:            loginKeys,
	}
)

type scenario struct {
	ID        string      `json:"id"`
	Client    client      `json:"client"`
	Call      call        `json:"call"`
	Secrets   []string    `json:"secrets"`
	Random    []float64   `json:"random"`
	AttemptS  []float64   `json:"attempt_s"`
	SleepLagS float64     `json:"sleep_lag_s"`
	Refuse    bool        `json:"refuse"`
	Server    []step      `json:"server"`
	Expect    expectation `json:"expect"`
}

type client struct {
	APIKey      string   `json:"api_key"`
	AdminToken  string   `json:"admin_token"`
	Project     *string  `json:"project"`
	Policy      *string  `json:"policy"`
	DeadlineS   *float64 `json:"deadline_s"`
	MaxAttempts *int     `json:"max_attempts"`
}

type call struct {
	Operation string         `json:"operation"`
	Args      map[string]any `json:"args"`
}

type step struct {
	Status          int               `json:"status"`
	Headers         map[string]string `json:"headers"`
	RetryAfterDateS *int              `json:"retry_after_date_s"`
	Body            json.RawMessage   `json:"body"`
	BodyText        *text             `json:"body_text"`
	Fault           string            `json:"fault"`
	DelayHeadersMS  int               `json:"delay_headers_ms"`
	DelayBodyMS     int               `json:"delay_body_ms"`
}

type expectation struct {
	InvalidArgument bool           `json:"invalid_argument"`
	Result          map[string]any `json:"result"`
	Error           *expectedError `json:"error"`
	Request         *expectedCall  `json:"request"`
	Requests        int            `json:"requests"`
	Attempts        *int           `json:"attempts"`
	DeadlinesS      []float64      `json:"deadlines_s"`
	SleepsS         []float64      `json:"sleeps_s"`
}

type expectedCall struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
}

type expectedError struct {
	Kind        string   `json:"kind"`
	StatusCode  *int     `json:"status_code"`
	Outcome     *string  `json:"outcome"`
	Code        *string  `json:"code"`
	CallID      *string  `json:"call_id"`
	Reason      *string  `json:"reason"`
	RetryAfterS *between `json:"retry_after_s"`
	BodyText    *text    `json:"body_text"`
	BodyJSON    any      `json:"body_json"`
}

type between struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

func (b *between) UnmarshalJSON(content []byte) error {
	var exact float64
	if json.Unmarshal(content, &exact) == nil {
		*b = between{exact, exact}
		return nil
	}
	type plain between
	if err := decodeStrict(bytes.NewReader(content), (*plain)(b)); err != nil {
		return fmt.Errorf("number or {min, max}: %w", err)
	}
	return nil
}

type text string

func (t *text) UnmarshalJSON(content []byte) error {
	var whole string
	if json.Unmarshal(content, &whole) == nil {
		*t = text(whole)
		return nil
	}
	var parts []struct {
		Text   string `json:"text"`
		Repeat int    `json:"repeat"`
	}
	if err := decodeStrict(bytes.NewReader(content), &parts); err != nil {
		return fmt.Errorf("text or a list of {text, repeat}: %w", err)
	}
	var joined strings.Builder
	for _, part := range parts {
		if part.Repeat < 1 {
			return errors.New("repeat must be positive")
		}
		joined.WriteString(strings.Repeat(part.Text, part.Repeat))
	}
	*t = text(joined.String())
	return nil
}

func decodeStrict(source io.Reader, target any) error {
	decoder := json.NewDecoder(source)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("content follows the JSON value")
	}
	return nil
}

func loadScenarios(root fs.FS) (map[string]scenario, error) {
	names, err := fs.Glob(root, "*.json")
	if err != nil {
		return nil, fmt.Errorf("list scenarios: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("no scenarios found")
	}
	operations, err := adminOperations()
	if err != nil {
		return nil, err
	}
	loaded := map[string]scenario{}
	for _, name := range names {
		content, err := fs.ReadFile(root, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		var item scenario
		if err := decodeStrict(bytes.NewReader(content), &item); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if item.ID != strings.TrimSuffix(path.Base(name), ".json") {
			return nil, fmt.Errorf("%s: id %q does not match the file name", name, item.ID)
		}
		if err := item.validate(operations); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		loaded[item.ID] = item
	}
	return loaded, nil
}

func adminOperations() ([]string, error) {
	document, err := admin.Read()
	if err != nil {
		return nil, fmt.Errorf("load the management contract: %w", err)
	}
	operations := []string{loginWait}
	for _, methods := range document.Paths {
		for _, operation := range methods {
			if !operation.BrowserOnly {
				operations = append(operations, operation.ID)
			}
		}
	}
	return operations, nil
}

func (s *scenario) admin() bool {
	return s.Call.Operation != "chat" && s.Call.Operation != "systemone"
}

func (s *scenario) attempts() int {
	if s.Expect.Attempts != nil {
		return *s.Expect.Attempts
	}
	return s.Expect.Requests
}

func (s *scenario) validate(operations []string) error {
	expect := s.Expect
	outcomes := 0
	for _, present := range []bool{expect.InvalidArgument, expect.Result != nil, expect.Error != nil} {
		if present {
			outcomes++
		}
	}
	served := len(s.Server)
	switch {
	case s.admin() && !slices.Contains(operations, s.Call.Operation):
		return fmt.Errorf("unknown operation %q", s.Call.Operation)
	case s.Call.Args == nil:
		return errors.New("call.args is required")
	case s.Client.APIKey == "" || s.Client.AdminToken == "":
		return errors.New("client.api_key and client.admin_token are required")
	case outcomes != 1:
		return errors.New("expect needs exactly one of invalid_argument, result and error")
	case expect.Requests != served:
		return fmt.Errorf("expect.requests is %d but server answers %d", expect.Requests, served)
	case (expect.Request != nil) != (served > 0):
		return errors.New("expect.request is required exactly when the server answers")
	case s.Refuse && served > 0:
		return errors.New("a refused connection has no server steps")
	case s.Refuse && expect.Attempts == nil:
		return errors.New("a refused connection needs expect.attempts")
	case !s.Refuse && !expect.InvalidArgument && served == 0:
		return errors.New("server is empty")
	case expect.DeadlinesS != nil && len(expect.DeadlinesS) != served:
		return errors.New("expect.deadlines_s needs one entry per request")
	}
	for index, item := range s.Server {
		if err := item.validate(); err != nil {
			return fmt.Errorf("server[%d]: %w", index, err)
		}
	}
	if expect.Error != nil {
		if _, ok := parentKinds[expect.Error.Kind]; !ok {
			return fmt.Errorf("unknown error kind %q", expect.Error.Kind)
		}
	}
	for key := range expect.Result {
		if !slices.Contains(resultKeys[s.Call.Operation], key) {
			return fmt.Errorf("%s has no result field %q", s.Call.Operation, key)
		}
	}
	return nil
}

func (s step) validate() error {
	needsResponse := !slices.Contains(headerFaults, s.Fault)
	content := s.content()
	switch {
	case s.Fault != "" && needsResponse && !slices.Contains(bodyFaults, s.Fault):
		return fmt.Errorf("unknown fault %q", s.Fault)
	case !needsResponse && (s.Status != 0 || s.Body != nil || s.BodyText != nil || s.Headers != nil):
		return fmt.Errorf("%s sends no complete response head", s.Fault)
	case needsResponse && (s.Status < 200 || s.Status > 599):
		return fmt.Errorf("status %d is outside 200..599", s.Status)
	case s.Body != nil && s.BodyText != nil:
		return errors.New("body and body_text exclude each other")
	case s.Fault != "" && needsResponse && len(content) < 2:
		return fmt.Errorf("%s needs at least two body bytes", s.Fault)
	case !utf8.Valid(content):
		return errors.New("the body is not UTF-8")
	case s.DelayHeadersMS < 0 || s.DelayBodyMS < 0:
		return errors.New("a delay is negative")
	}
	return nil
}

func (s step) content() []byte {
	if s.BodyText != nil {
		return []byte(*s.BodyText)
	}
	var compact bytes.Buffer
	if json.Compact(&compact, s.Body) != nil {
		return nil
	}
	return compact.Bytes()
}
