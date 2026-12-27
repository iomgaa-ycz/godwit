package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/responses"
)

const (
	ID = "codex"

	Protocol    = "openai-responses"
	defaultBase = "https://chatgpt.com/backend-api/codex"
)

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"upstream"}, Builtin: true, Apply: apply})
}

func strict(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("decode JSON settings: %w", err)
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON data")
	}
	return nil
}

func apply(ctx contract.Ctx) error {
	if _, err := prompts(); err != nil {
		return fmt.Errorf("codex: load bundled prompts: %w", err)
	}
	var conf struct {
		Dir string `json:"dir"`
	}
	if err := strict(ctx.Config(), &conf); err != nil {
		return fmt.Errorf("codex: plugin configuration: %w", err)
	}
	if conf.Dir == "" {
		return errors.New("codex: dir is required")
	}
	store, err := codexauth.Open(conf.Dir)
	if err != nil {
		return fmt.Errorf("codex: enable token directory: %w", err)
	}
	ctx.OnDispose(func() {
		if err := store.Close(); err != nil {
			slog.Error("close codex token directory", "err", err)
		}
	})
	resetProcess.apply(codexauth.ActiveDirs())
	a := &adapter{client: newHTTPClient(), resetClient: newResetHTTPClient(), tokens: store}
	ctx.OnDispose(a.client.CloseIdleConnections)
	ctx.OnDispose(a.resetClient.CloseIdleConnections)
	undo, err := ctx.Registry().Upstream(ID, a)
	if err != nil {
		return fmt.Errorf("codex: register upstream: %w", err)
	}
	ctx.OnDispose(undo)
	return nil
}

func newHTTPClient() *http.Client {
	client := httpsend.NewHTTP1Client()

	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

type tokenStore interface {
	Get(context.Context, []byte, string, string) (codexauth.Record, error)
	Recover(context.Context, []byte, string, string, contract.Credential) (codexauth.Record, error)
}
type adapter struct {
	client       *http.Client
	resetClient  *http.Client
	tokens       tokenStore
	resets       *resetState
	invalidQuota atomic.Uint64
}

var _ contract.QuotaQuerier = (*adapter)(nil)

func (*adapter) Protocol() string                              { return Protocol }
func (*adapter) Prefill(contract.UpstreamAccount, string) bool { return false }

type settings struct {
	BaseURL      string
	Instructions string
	AutoReset    string
}

func (*adapter) ParseAccount(raw json.RawMessage) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte(`{}`)
	}
	var s struct {
		Base         json.RawMessage `json:"base_url"`
		Instructions json.RawMessage `json:"instructions"`
		AutoReset    json.RawMessage `json:"auto_reset"`
	}
	if err := strict(raw, &s); err != nil {
		return nil, fmt.Errorf("codex: account settings: %w", err)
	}
	out := settings{BaseURL: defaultBase, Instructions: "codex"}
	if s.Instructions != nil {
		if json.Unmarshal(s.Instructions, &out.Instructions) != nil || string(s.Instructions) == "null" || (out.Instructions != "codex" && out.Instructions != "empty") {
			return nil, errors.New("codex: instructions must be codex or empty")
		}
	}
	if s.Base != nil {
		if json.Unmarshal(s.Base, &out.BaseURL) != nil || string(s.Base) == "null" {
			return nil, errors.New("codex: base_url must be a string")
		}
		b, _ := json.Marshal(httpsend.Settings{BaseURL: out.BaseURL})
		if _, err := httpsend.ParseSettings(b); err != nil {
			return nil, fmt.Errorf("codex: %w", err)
		}
	}
	out.BaseURL = strings.TrimRight(out.BaseURL, "/")
	if s.AutoReset != nil {
		if json.Unmarshal(s.AutoReset, &out.AutoReset) != nil || string(s.AutoReset) == "null" || (out.AutoReset != "week" && out.AutoReset != "expiring" && out.AutoReset != "both") {
			return nil, errors.New("codex: auto_reset must be week, expiring or both")
		}
		if !strings.HasSuffix(out.BaseURL, "/codex") {
			return nil, errors.New("codex: auto_reset requires a /codex base URL")
		}
	}
	return out, nil
}

func sign(req *http.Request, r codexauth.Record, session string, model bool) {
	req.Header.Set("Authorization", "Bearer "+string(r.AccessToken.Reveal()))
	if r.AccountID != "" {
		req.Header.Set("chatgpt-account-id", r.AccountID)
	}
	req.Header.Set("originator", codexauth.Originator)
	req.Header.Set("User-Agent", codexauth.UserAgent())
	req.Header.Set("Accept", "application/json")
	if model {
		req.Header.Set("version", codexauth.Version)
		req.Header.Set("OpenAI-Beta", "responses=experimental")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.Header.Set("session-id", session)
			req.Header.Set("thread-id", session)
		}
	}
}

func (a *adapter) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, acct contract.UpstreamAccount) (contract.Reply, error) {
	if call.DirectKey {
		return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "codex does not accept caller-supplied keys"}
	}
	set, ok := acct.Settings.(settings)
	if !ok {
		return contract.Reply{}, &contract.InternalError{Message: "codex: invalid parsed settings"}
	}
	pass := call.Protocol == Protocol
	build := func() ([]byte, string, error) {
		return upstreamBody(try.Request.Body, try.Target.Model, set.Instructions)
	}
	if pass {
		build = func() ([]byte, string, error) { return passBody(try.Request.Body, try.Target.Model) }
	}
	body, session, err := build()
	if err != nil {
		return contract.Reply{}, &contract.InternalError{Message: "codex: build request", Err: err}
	}
	tok, err := a.tokens.Get(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy)
	if err != nil {
		return contract.Reply{}, tokenFailure(ctx, err)
	}
	keys := tokenKeys(tok)
	for n := 0; n < 2; n++ {
		req, release, err := httpsend.NewRequest(ctx, http.MethodPost, set.BaseURL+"/responses", body)
		if err != nil {
			return contract.Reply{}, &contract.InternalError{Message: "codex: build request", Err: err}
		}
		sign(req, tok, session, true)
		req = httpsend.WithProxy(req, acct.Proxy)
		res, err := a.client.Do(req) //nolint:bodyclose
		release()
		proxies := httpsend.Proxies(req)
		if err != nil {
			if ctx.Err() != nil {
				return contract.Reply{}, fmt.Errorf("codex: send: %w", ctx.Err())
			}
			return contract.Reply{}, fmt.Errorf("codex: send: %w", httpsend.ConnectionFailureAll(err, keys, proxies...))
		}
		hdr := httpsend.ResponseHeaderAll(res.Header, keys, proxies...)
		q := a.headerQuota(ctx, res.Header, hdr, time.Now())
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			f := httpFailure(ctx, res, try.Target.Model, q, hdr)
			redact(f, keys, proxies...)
			if res.StatusCode == 401 {
				if n == 1 {
					f.Cooldown = &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}
					return contract.Reply{}, f
				}
				next, re := a.tokens.Recover(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy, tok.AccessToken)
				if re != nil {
					if ctx.Err() != nil {
						return contract.Reply{}, fmt.Errorf("codex: recover: %w", ctx.Err())
					}
					var refresh *codexauth.RefreshError
					if errors.As(re, &refresh) && refresh.Permanent {
						f.Cooldown = &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}
					}
					return contract.Reply{}, f
				}
				keys = append(keys, tokenKeys(next)...)
				tok = next
				continue
			}
			return contract.Reply{}, f
		}
		back := map[string]string{}
		if r, ok := try.Request.IR.(*ir.Request); ok {
			for _, t := range r.Tools {
				back[responses.ToolName(t.Name)] = t.Name
			}
		}
		s := newStream(ctx, res, try.Target.Model, keys, back, q, proxies...)
		s.pass, s.gather = pass, pass && !call.Stream
		if call.Stream {
			return contract.Reply{Stream: s, Header: hdr}, nil
		}
		return whole(s, hdr, q)
	}
	return contract.Reply{}, &contract.InternalError{Message: "codex: retry exhausted"}
}

func tokenFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("codex: token: %w", ctx.Err())
	}
	var re *codexauth.RefreshError
	if errors.Is(err, codexauth.ErrSeedInvalid) || (errors.As(err, &re) && re.Permanent) {
		return &contract.Failure{Category: contract.SourceDead, Message: "codex login unavailable; sign in again", Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}
	}
	return &contract.Failure{Category: contract.Transient, Unreached: true, Message: "codex token unavailable", Err: err}
}

func tokenKeys(r codexauth.Record) []contract.Credential {
	return []contract.Credential{r.AccessToken, r.RefreshToken, r.IDToken}
}

func redact(f *contract.Failure, keys []contract.Credential, proxies ...*url.URL) {
	httpsend.RedactFailureAll(f, keys, proxies...)
}
