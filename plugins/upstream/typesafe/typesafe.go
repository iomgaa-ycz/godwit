package typesafe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	ID = "typesafe"

	Name = "typesafe"

	Protocol = "typesafe-systemone"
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

var _ contract.Upstream = (*adapter)(nil)

func newAdapter() *adapter {
	return &adapter{client: httpsend.NewClient()}
}

func (*adapter) Protocol() string { return Protocol }

func (*adapter) ParseAccount(settings json.RawMessage) (any, error) {
	var keys map[string]json.RawMessage
	if json.Unmarshal(settings, &keys) == nil {
		for k := range keys {
			if strings.EqualFold(k, "user_agent") {
				return nil, fmt.Errorf("%s: user_agent is not a setting of a typesafe account", ID)
			}
		}
	}
	s, err := httpsend.ParseSettings(settings)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	return s, nil
}

func (*adapter) Prefill(contract.UpstreamAccount, string) bool { return false }

func internal(msg string, err error) error {
	return &contract.InternalError{Message: ID + ": " + msg, Err: err}
}

func (a *adapter) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, account contract.UpstreamAccount) (contract.Reply, error) {
	if call.Stream {
		return contract.Reply{}, internal("send", errors.New("a systemone call has no streamed reply"))
	}
	set, err := httpsend.SettingsOf(account.Settings)
	if err != nil {
		return contract.Reply{}, internal("account "+account.ID, err)
	}
	if account.Credential.IsZero() {
		return contract.Reply{}, internal("account "+account.ID, errors.New("the account has no key"))
	}
	body, err := upstreamBody(try.Request.Body, try.Target.Model)
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}

	req, release, err := httpsend.NewRequest(ctx, http.MethodPost, strings.TrimSuffix(set.BaseURL, "/")+"/systemone", body)
	if err != nil {
		return contract.Reply{}, internal("build the upstream request", err)
	}
	key := account.Credential

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+string(key.Reveal()))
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
		return contract.Reply{}, httpError(ctx, res, try.Target.Model, key, hdr, proxies...)
	}
	return whole(ctx, res, key, hdr, proxies...)
}

func upstreamBody(body []byte, model string) ([]byte, error) {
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
	return out, nil
}
