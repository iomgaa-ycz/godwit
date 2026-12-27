package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/glmcoding"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	ID = "openai-compat"

	Name = "openai-compat"

	Protocol = "openai-chat"
)

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"upstream"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	a := newAdapter()
	undo, err := ctx.Registry().Upstream(Name, a)
	if err != nil {
		return fmt.Errorf("%s: register upstream: %w", ID, err)
	}
	ctx.OnDispose(undo)
	ctx.OnDispose(a.client.CloseIdleConnections)
	return nil
}

func checkConfig(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return fmt.Errorf("%s: takes no configuration (only null or {}): %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: configuration has data after its JSON value", ID)
	}
	return nil
}

type adapter struct {
	client *http.Client
}

var (
	_ contract.Upstream         = (*adapter)(nil)
	_ contract.ThinkingReleaser = (*adapter)(nil)
	_ contract.QuotaQuerier     = (*adapter)(nil)
)

func newAdapter() *adapter {
	return &adapter{client: httpsend.NewClient()}
}

func (*adapter) Protocol() string { return Protocol }

func (*adapter) ParseAccount(settings json.RawMessage) (any, error) {
	s, err := glmcoding.ParseSettings(settings)
	if err == nil {
		err = glmcoding.Check(s.Plan, s.BaseURL, "/api/coding/paas/v4")
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	if s.Plan == "deepseek" {
		s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	}
	return s, nil
}

func (*adapter) Prefill(contract.UpstreamAccount, string) bool { return false }

func (*adapter) ReleaseThinking(_ contract.UpstreamAccount, model string) (bool, error) {
	m := strings.ToLower(model)
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	held := strings.HasPrefix(m, "claude") || strings.HasPrefix(m, "gpt-") ||
		strings.Contains(m, "codex") || strings.HasPrefix(m, "gemini") ||
		(len(m) > 1 && m[0] == 'o' && m[1] >= '1' && m[1] <= '9')
	return !held, nil
}

func internal(msg string, err error) error {
	return &contract.InternalError{Message: ID + ": " + msg, Err: err}
}

func (a *adapter) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, account contract.UpstreamAccount) (contract.Reply, error) {
	set, ok := account.Settings.(glmcoding.Settings)
	if !ok {
		return contract.Reply{}, internal("account "+account.ID, fmt.Errorf("account settings are %T, not parsed OpenAI-compatible settings", account.Settings))
	}
	if account.Credential.IsZero() {
		return contract.Reply{}, internal("account "+account.ID, errors.New("the account has no key"))
	}
	collect := !call.Stream && dashScope(set.BaseURL)
	upstreamStream := call.Stream || collect
	requestBody := try.Request.Body
	var err error
	if collect {

		requestBody, err = sjson.SetBytes(requestBody, "stream", true)
		if err != nil {
			return contract.Reply{}, internal("request an upstream stream", err)
		}
	}
	body, err := upstreamBody(requestBody, try.Target.Model, upstreamStream)
	if err == nil && deepSeekHost(set.BaseURL) {
		body, err = deepSeekBody(body)
	}
	if err == nil && kimiHost(set.BaseURL) {
		body, err = kimiBody(body)
	}
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}

	req, release, err := httpsend.NewRequest(ctx, http.MethodPost, strings.TrimSuffix(set.BaseURL, "/")+"/chat/completions", body)
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}
	key := account.Credential
	req.Header.Set("Content-Type", "application/json")

	req.Header.Set("Authorization", "Bearer "+string(key.Reveal()))
	req.Header.Set("User-Agent", set.Agent())
	if upstreamStream {
		req.Header.Set("Accept", "text/event-stream")
	}

	req = httpsend.WithProxy(req, account.Proxy)
	res, err := a.client.Do(req) //nolint:bodyclose
	release()
	proxies := httpsend.Proxies(req)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return contract.Reply{}, fmt.Errorf("%s: send: %w", ID, cerr)
		}
		return contract.Reply{}, fmt.Errorf("%s: send: %w", ID, httpsend.ConnectionFailure(err, key, proxies...))
	}

	hdr := httpsend.ResponseHeader(res.Header, key, proxies...)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return contract.Reply{}, a.httpError(ctx, res, try.Target.Model, key, hdr, proxies...)
	}
	if upstreamStream {
		s := newStream(ctx, res, try.Target.Model, key, proxies...)
		if collect {
			return collectDashScope(s, hdr)
		}
		return contract.Reply{Stream: s, Header: hdr}, nil
	}
	return a.whole(ctx, res, try.Target.Model, key, hdr, proxies...)
}

func (*adapter) httpError(ctx context.Context, res *http.Response, model string, key contract.Credential, hdr http.Header, proxies ...*url.URL) error {
	defer httpsend.CloseBody(ID, res.Body)
	b, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("%s: read the error reply: %w", ID, cerr)
		}
		return &contract.Failure{
			Category: contract.Transient,
			Status:   res.StatusCode,
			Message:  "reading the upstream's error reply failed",
			Err:      httpsend.RedactErr(err, key, proxies...),
			Header:   hdr,
		}
	}
	f := classify(res.StatusCode, res.Header, b, model, time.Now())
	httpsend.RedactFailure(f, key, proxies...)
	f.Header = hdr
	return f
}

func (*adapter) whole(ctx context.Context, res *http.Response, model string, key contract.Credential, hdr http.Header, proxies ...*url.URL) (contract.Reply, error) {
	defer httpsend.CloseBody(ID, res.Body)
	fail := func(f *contract.Failure) (contract.Reply, error) {
		f.Header = hdr
		return contract.Reply{}, f
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ReplyBodyMost+1))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return contract.Reply{}, fmt.Errorf("%s: read the reply: %w", ID, cerr)
		}
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "reading the upstream reply failed",
			Err:      httpsend.RedactErr(err, key, proxies...),
		})
	}
	if len(b) > httpsend.ReplyBodyMost {
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  fmt.Sprintf("upstream reply is over %d bytes", httpsend.ReplyBodyMost),
		})
	}
	if !json.Valid(b) {
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "upstream reply is not JSON",
		})
	}
	if status, ok := dataError(b, ""); ok {

		f := classify(status, okHeaders, b, model, time.Now())
		httpsend.RedactFailure(f, key, proxies...)
		return fail(f)
	}
	r, use, finish, err := parseWhole(b)
	if err != nil {
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "upstream reply is not a chat completion",
			Err:      httpsend.RedactErr(err, key, proxies...),
		})
	}
	return contract.Reply{Result: &contract.Result{
		Raw:          b,
		Protocol:     Protocol,
		Payload:      r,
		Usage:        use,
		FinishReason: finish,
	}, Header: hdr}, nil
}

func parseWhole(b []byte) (ir.Result, contract.Usage, string, error) {
	var w struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			Message      json.RawMessage `json:"message"`
			FinishReason string          `json:"finish_reason"`
		} `json:"choices"`
		Usage *cUsage `json:"usage"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return ir.Result{}, nil, "", fmt.Errorf("decode the reply: %w", err)
	}
	res := ir.Result{ID: w.ID, Model: w.Model}
	var use contract.Usage
	if w.Usage.counted() {
		res.Usage = w.Usage.usage()
		use = measured(res.Usage)
	}
	if len(w.Choices) == 0 {
		res.Stop = "stop"
		return res, use, "", nil
	}
	c := w.Choices[0]
	var m delta
	if len(c.Message) > 0 && string(c.Message) != "null" {
		if err := json.Unmarshal(c.Message, &m); err != nil {
			return ir.Result{}, nil, "", fmt.Errorf("decode the reply's message: %w", err)
		}
		res.OtherText = otherText(c.Message)
	}
	t := m.ReasoningContent
	if t == "" {
		t = m.Reasoning
	}
	if t != "" {
		res.Parts = append(res.Parts, ir.Part{Kind: ir.Thinking, Text: t})
	}
	if s := text(m.Content); s != "" {
		res.Parts = append(res.Parts, ir.Part{Kind: ir.Text, Text: s})
	}
	if m.Refusal != "" {
		res.Parts = append(res.Parts, ir.Part{Kind: ir.Refusal, Text: m.Refusal})
	}
	tools := false
	for _, tc := range m.ToolCalls {
		args, form := tc.args()

		if args = strings.TrimSpace(args); args == "" {
			args = "{}"
		}
		res.Parts = append(res.Parts, ir.Part{
			Kind: ir.ToolCall, ID: tc.ID, ToolType: tc.Type, Name: tc.Function.Name,
			Args: json.RawMessage(args), ArgsForm: form,
		})
		tools = true
	}
	res.FinishRaw = c.FinishReason
	res.Stop = stopFromChat(c.FinishReason)

	if tools && (c.FinishReason == "" || res.Stop == "stop") {
		res.Stop = "tool"
	}
	return res, use, c.FinishReason, nil
}

func upstreamBody(body []byte, model string, stream bool) ([]byte, error) {
	if model == "" {
		return nil, errors.New("the attempt names no model")
	}
	if !gjson.ValidBytes(body) {
		return nil, errors.New("the request body is not JSON")
	}
	out, err := httpsend.RewriteModel(body, model)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	if stream {
		if gjson.GetBytes(out, "stream_options.include_usage").Type != gjson.True {
			if out, err = sjson.SetBytes(out, "stream_options.include_usage", true); err != nil {
				return nil, fmt.Errorf("set stream_options.include_usage: %w", err)
			}
		}
	}
	return out, nil
}
