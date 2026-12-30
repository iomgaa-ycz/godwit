package godwit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type scenario struct {
	ID     string `json:"id"`
	Client struct {
		APIKey      string   `json:"api_key"`
		AdminToken  string   `json:"admin_token"`
		Project     string   `json:"project"`
		Policy      string   `json:"policy"`
		DeadlineS   *float64 `json:"deadline_s"`
		MaxAttempts *int     `json:"max_attempts"`
	} `json:"client"`
	Call struct {
		Operation string    `json:"operation"`
		Args      arguments `json:"args"`
	} `json:"call"`
	Random    []float64 `json:"random"`
	AttemptS  []float64 `json:"attempt_s"`
	SleepLagS float64   `json:"sleep_lag_s"`
}

type virtualClock struct {
	now      time.Time
	random   []float64
	attempts []float64
	lag      time.Duration
	sleeps   []float64
}

type pacedTransport struct {
	clock *virtualClock
	next  http.RoundTripper
}

func (p pacedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := p.next.RoundTrip(request)
	if len(p.clock.attempts) > 0 {
		p.clock.now = p.clock.now.Add(time.Duration(p.clock.attempts[0] * float64(time.Second)))
		p.clock.attempts = p.clock.attempts[1:]
	}
	return response, err
}

func (v *virtualClock) install(client *Client) {
	client.timing.now = func() time.Time { return v.now }
	client.timing.sleep = func(ctx context.Context, wait time.Duration) error {
		v.sleeps = append(v.sleeps, wait.Seconds())
		v.now = v.now.Add(wait + v.lag)
		return ctx.Err()
	}
	client.timing.random = func() float64 {
		value := v.random[0]
		if len(v.random) > 1 {
			v.random = v.random[1:]
		}
		return value
	}
}

type stub struct {
	address string
	client  *http.Client
}

func startStub(t *testing.T) *stub {
	t.Helper()
	binary := buildBinary(t, repository, "./tools/sdkstub")
	running := startProcess(t, binary, "-scenarios", "../../api/sdk/scenarios")
	var started struct {
		ControlURL string `json:"control_url"`
	}
	running.readLine(t, &started)
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return &stub{address: started.ControlURL, client: &http.Client{Transport: transport, Timeout: time.Minute}}
}

func (s *stub) post(t *testing.T, path string, body, target any) {
	t.Helper()
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	response, err := s.client.Post(s.address+path, "application/json", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("%s: HTTP %d", path, response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(target); err != nil {
		t.Fatal(err)
	}
}

type stubRun struct {
	Run     string `json:"run"`
	BaseURL string `json:"base_url"`
}

type stubVerdict struct {
	OK       bool     `json:"ok"`
	Failures []string `json:"failures"`
}

func TestSharedScenarios(t *testing.T) {
	control := startStub(t)
	for _, item := range readAll[scenario](t, "../../api/sdk/scenarios/*.json") {
		t.Run(item.ID, func(t *testing.T) {
			recorder.track(t, "scenario", item.ID)
			var run stubRun
			control.post(t, "/scenarios/"+item.ID+"/runs", struct{}{}, &run)
			var verdict stubVerdict
			control.post(t, "/runs/"+run.Run+"/verify", observe(t, item, run.BaseURL), &verdict)
			if !verdict.OK {
				t.Fatal(strings.Join(verdict.Failures, "\n"))
			}
		})
	}
}

func TestStubVerdictCanFail(t *testing.T) {
	control := startStub(t)
	var run stubRun
	control.post(t, "/scenarios/chat-success/runs", struct{}{}, &run)
	var verdict stubVerdict
	control.post(t, "/runs/"+run.Run+"/verify", map[string]any{"invalid_argument": true}, &verdict)
	if verdict.OK || len(verdict.Failures) == 0 {
		t.Fatal("the stub accepted a wrong observation")
	}
}

func scenarioClient(t *testing.T, item scenario, baseURL string, clock *virtualClock) (*Client, error) {
	t.Helper()
	transport := defaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	opts := Options{
		APIKey: item.Client.APIKey, AdminToken: item.Client.AdminToken,
		Project: item.Client.Project, Policy: item.Client.Policy,
		HTTPClient: &http.Client{Transport: pacedTransport{clock, transport}},
	}
	if item.Client.DeadlineS != nil {
		deadline, err := Seconds(*item.Client.DeadlineS)
		if err != nil {
			return nil, err
		}
		opts.Deadline = deadline
	}
	build := New
	if item.Client.MaxAttempts != nil {
		opts.MaxAttempts, build = *item.Client.MaxAttempts, newClient
	}
	client, err := build(baseURL, opts)
	if err != nil {
		return nil, err
	}
	clock.install(client)
	return client, nil
}

func observe(t *testing.T, item scenario, baseURL string) map[string]any {
	t.Helper()
	logs := captureLogs(t)
	clock := &virtualClock{
		now: time.Now(), random: item.Random, attempts: item.AttemptS, sleeps: []float64{},
		lag: time.Duration(item.SleepLagS * float64(time.Second)),
	}
	if len(clock.random) == 0 {
		clock.random = []float64{0.5}
	}
	var result any
	client, err := scenarioClient(t, item, baseURL, clock)
	if err == nil {
		result, err = invoke(t, client, item.Call.Operation, item.Call.Args)
	}
	seen := map[string]any{}
	text := logs.String()
	var failure *Error
	switch {
	case errors.As(err, &failure):
		seen["error"], seen["attempts"] = errorFields(failure), failure.Attempts
	case err != nil:
		seen["invalid_argument"] = true
	default:
		seen["result"] = resultFields(result)
		switch model := result.(type) {
		case *ChatResponse:
			seen["attempts"] = model.Attempts
		case *SystemOneResponse:
			seen["attempts"] = model.Attempts
		}
	}
	if err != nil {
		text += fmt.Sprintf("\n%v\n%+v\n%#v", err, err, err)
	}
	seen["text"], seen["sleeps_s"] = text, clock.sleeps
	return seen
}

func presentText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func resultFields(result any) map[string]any {
	seen := map[string]any{"body": rawAnswer(result)}
	served := func(from Identity) {
		seen["call_id"] = presentText(from.CallID)
		seen["policy"] = presentText(from.Policy)
		seen["gateway_model"] = presentText(from.GatewayModel)
		seen["upstream_model"] = presentText(from.UpstreamModel)
		seen["account"] = presentText(from.Account)
		seen["upstream_request_id"] = presentText(from.UpstreamRequestID)
	}
	switch typed := result.(type) {
	case *ChatResponse:
		served(typed.Identity)
		seen["text"], seen["finish_reason"], seen["model"] = typed.Text, typed.FinishReason, typed.Model
		seen["input_tokens"], seen["output_tokens"] = typed.InputTokens, typed.OutputTokens
		seen["cache_read_tokens"] = typed.CacheReadTokens
	case *SystemOneResponse:
		served(typed.Identity)
		seen["input_tokens"], seen["output_tokens"] = typed.InputTokens, typed.OutputTokens
	case *Restore:
		seen["restored"] = typed.Restored()
	case *Reload:
		skipped := []string{}
		for _, source := range typed.Skipped() {
			skipped = append(skipped, source.Source)
		}
		seen["ok"], seen["skipped"] = typed.OK(), skipped
	case *RevokeMyTokenResult:
		seen["revoked"] = typed.Revoked()
	case *CodexLoginStatus:
		seen["status"], seen["terminal"] = typed.Status, typed.Terminal()
		seen["plan_type"], seen["error"] = typed.PlanType, typed.Error
	}
	return seen
}

var kindNames = []struct {
	kind error
	name string
}{
	{ErrModelNotFound, "ModelNotFoundError"},
	{ErrProjectFull, "ProjectFullError"},
	{ErrBudgetExceeded, "BudgetExceededError"},
	{ErrGatewayUnavailable, "GatewayUnavailableError"},
	{ErrCallDeadlineExceeded, "CallDeadlineExceeded"},
	{ErrResultInvalid, "ResultInvalidError"},
	{ErrGatewayInternal, "GatewayInternalError"},
	{ErrAuthentication, "AuthenticationError"},
	{ErrPermissionDenied, "PermissionDeniedError"},
	{ErrRequestRejected, "RequestRejectedError"},
	{ErrAdmin, "AdminError"},
	{ErrTransport, "GodwitTransportError"},
	{ErrResponseFormat, "ResponseFormatError"},
}

func errorFields(failure *Error) map[string]any {
	kinds := []string{}
	for _, item := range kindNames {
		if errors.Is(failure, item.kind) {
			kinds = append(kinds, item.name)
		}
	}
	fields := map[string]any{
		"kinds":         append(kinds, "GodwitError"),
		"status_code":   nil,
		"outcome":       presentText(failure.Outcome),
		"code":          presentText(failure.Code),
		"call_id":       presentText(failure.CallID),
		"body_text":     failure.BodyText,
		"reason":        presentText(failure.Reason),
		"retry_after_s": failure.RetryAfter,
	}
	if failure.StatusCode != 0 {
		fields["status_code"] = failure.StatusCode
	}
	return fields
}
