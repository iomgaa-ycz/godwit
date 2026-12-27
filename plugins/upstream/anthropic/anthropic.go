package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/glmcoding"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	ID = "anthropic"

	Name = "anthropic"

	Protocol = "anthropic-messages"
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

	prefillMu       sync.RWMutex
	refusedPrefills map[prefillKey]bool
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

type accountSettings struct {
	httpsend.Settings
	AuthHeader string
	Plan       glmcoding.Plan
}

func (*adapter) ParseAccount(settings json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(settings))
	dec.DisallowUnknownFields()
	var raw struct {
		httpsend.Settings
		AuthHeader json.RawMessage `json:"auth_header"`
		Plan       glmcoding.Plan  `json:"plan"`
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("%s: decode account settings: %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: account settings have data after their JSON value", ID)
	}
	var auth string
	if raw.AuthHeader != nil {
		if bytes.Equal(bytes.TrimSpace(raw.AuthHeader), []byte("null")) || json.Unmarshal(raw.AuthHeader, &auth) != nil {
			return nil, fmt.Errorf("%s: auth_header must be a string", ID)
		}
	}
	switch auth {
	case "", "both", "x-api-key", "bearer":
	default:
		return nil, fmt.Errorf("%s: auth_header must be empty, both, x-api-key or bearer", ID)
	}
	base, err := json.Marshal(raw.Settings)
	if err != nil {
		return nil, fmt.Errorf("%s: encode base settings: %w", ID, err)
	}
	s, err := httpsend.ParseSettings(base)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	for _, suffix := range []string{"/v1/messages", "/v1"} {
		if base, ok := strings.CutSuffix(s.BaseURL, suffix); ok {
			s.BaseURL = base
			break
		}
	}
	if err := glmcoding.Check(raw.Plan, s.BaseURL, "/api/anthropic"); err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	return accountSettings{Settings: s, AuthHeader: auth, Plan: raw.Plan}, nil
}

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
	set, ok := account.Settings.(accountSettings)
	if !ok {
		return contract.Reply{}, internal("account "+account.ID, fmt.Errorf("account settings are %T, not parsed Messages settings", account.Settings))
	}
	if account.Credential.IsZero() {
		return contract.Reply{}, internal("account "+account.ID, errors.New("the account has no key"))
	}
	body, err := upstreamBody(try.Request.Body, try.Target.Model)
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}

	req, release, err := httpsend.NewRequest(ctx, http.MethodPost, set.BaseURL+"/v1/messages", body)
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}
	key := account.Credential
	req.Header.Set("Content-Type", "application/json")

	host := strings.ToLower(req.URL.Hostname())
	official := host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com")
	if official || set.AuthHeader != "bearer" {
		req.Header.Set("x-api-key", string(key.Reveal()))
	}
	if !official && set.AuthHeader != "x-api-key" {
		req.Header.Set("Authorization", "Bearer "+string(key.Reveal()))
	}
	req.Header.Set("anthropic-version", "2023-06-01")
	pass := call.Protocol == Protocol
	if pass {
		passHeaders(req.Header, try.Request.IR)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", set.Agent())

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
		return contract.Reply{}, a.httpError(ctx, res, try, account, body, hdr, proxies...)
	}
	s := newStream(ctx, res, try.Target.Model, pass, key, proxies...)
	s.said = resumedText(try.Request.IR)
	if call.Stream {
		return contract.Reply{Stream: s, Header: hdr}, nil
	}
	return a.whole(s, hdr)
}

func passHeaders(h http.Header, request any) {
	r, ok := request.(*ir.Request)
	if !ok || r == nil {
		return
	}
	for name, values := range r.Header {
		name = http.CanonicalHeaderKey(name)
		if !strings.HasPrefix(name, "Anthropic-") || contract.SensitiveHeader(name) {
			continue
		}
		if name != "Anthropic-Beta" {
			h[name] = slices.Clone(values)
			continue
		}
		var betas []string
		for _, v := range values {
			for _, b := range strings.Split(v, ",") {
				if b = strings.TrimSpace(b); b != "" && !strings.HasPrefix(b, "oauth-") {
					betas = append(betas, b)
				}
			}
		}
		if len(betas) > 0 {
			h.Set(name, strings.Join(betas, ","))
		}
	}
}

func (a *adapter) httpError(ctx context.Context, res *http.Response, try *contract.Attempt, account contract.UpstreamAccount, request []byte, hdr http.Header, proxies ...*url.URL) error {
	key := account.Credential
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
	a.rememberPrefillRefusal(res.StatusCode, b, request, account.ID, try.Target.Model)
	f := classify(res.StatusCode, res.Header, b, try.Target.Model, time.Now())
	httpsend.RedactFailure(f, key, proxies...)
	f.Header = hdr
	return f
}

func (*adapter) whole(s *stream, hdr http.Header) (contract.Reply, error) {
	defer httpsend.CloseBody(ID, s)
	var col ir.Collector
	var use contract.Usage
	var msg message
	for {
		ev, err := s.Next()
		if err != nil {
			return contract.Reply{}, &contract.Failure{
				Category: contract.Transient,
				Status:   http.StatusBadGateway,
				Message:  "collecting the upstream stream failed",
				Err:      err,
				Header:   hdr,
				Usage:    use,
			}
		}
		if ev.Class == contract.EventError {
			var f *contract.Failure
			if errors.As(ev.Err, &f) {
				f.Header, f.Usage = hdr, use
			}
			return contract.Reply{}, ev.Err
		}
		if s.dec.pass && len(ev.Raw) > 0 {
			if err := msg.add(ev.Raw); err != nil {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "upstream stream could not be assembled into a message", Err: err, Header: hdr, Usage: use}
			}
		}
		col.Add(ev.Payload.(ir.Event))
		use = contract.MergeUsage(use, ev.Usage)
		if ev.Class == contract.EventEnd {
			r := col.Finish()
			res := &contract.Result{Payload: r, Usage: use, FinishReason: r.FinishRaw}
			if s.dec.pass {
				raw, err := msg.bytes()
				if err != nil {
					return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "upstream stream could not be assembled into a message", Err: err, Header: hdr, Usage: use}
				}
				res.Raw, res.Protocol = raw, Protocol
			}
			return contract.Reply{Result: res, Header: hdr}, nil
		}
	}
}

func upstreamBody(body []byte, model string) ([]byte, error) {
	if model == "" || !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, errors.New("the request needs an object body and a model")
	}
	out, err := httpsend.RewriteModel(body, model)
	if err != nil {
		return nil, fmt.Errorf("set upstream model: %w", err)
	}
	out, err = sjson.SetBytes(out, "stream", true)
	if err != nil {
		return nil, fmt.Errorf("set upstream stream: %w", err)
	}
	out, err = thinkingOffAsTaken(out, model)
	if err != nil {
		return nil, err
	}
	return samplingAsTaken(out, model)
}
