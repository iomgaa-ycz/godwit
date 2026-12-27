package codex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/modellist"
)

var _ contract.ModelLister = (*adapter)(nil)

func (a *adapter) ListModels(ctx context.Context, acct contract.UpstreamAccount) ([]contract.ListedModel, error) {
	set, ok := acct.Settings.(settings)
	if !ok {
		return nil, &contract.InternalError{Message: "codex: invalid parsed settings"}
	}
	tok, err := a.tokens.Get(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("codex: list models tokens: %w", ctx.Err())
		}
		return nil, fmt.Errorf("codex: list models tokens: %w", err)
	}
	keys := tokenKeys(tok)
	address := set.BaseURL + "/models?client_version=" + url.QueryEscape(codexauth.Version)
	client := modellist.NoRedirect(a.client)
	for n := 0; n < 2; n++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, &contract.InternalError{Message: "codex: build model list request", Err: err}
		}
		sign(req, tok, "", false)
		req = httpsend.WithProxy(req, acct.Proxy)
		res, err := client.Do(req) //nolint:bodyclose
		proxies := httpsend.Proxies(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("codex: list models: %w", ctx.Err())
			}
			return nil, fmt.Errorf("codex: list models: %w", httpsend.ConnectionFailureAll(err, keys, proxies...))
		}
		body, readErr := modellist.ReadBody(res.Body, modellist.CodexBytes)
		httpsend.CloseBody(ID, res.Body)
		if res.StatusCode == http.StatusUnauthorized && n == 0 {
			next, re := a.tokens.Recover(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy, tok.AccessToken)
			if re != nil {
				if ctx.Err() != nil {
					return nil, fmt.Errorf("codex: list models refresh: %w", ctx.Err())
				}
				return nil, fmt.Errorf("codex: list models refresh (status %d): %w", res.StatusCode, httpsend.RedactErrAll(re, keys, proxies...))
			}
			keys = append(keys, tokenKeys(next)...)
			tok = next
			continue
		}
		if res.StatusCode != http.StatusOK {
			f := &contract.Failure{
				Category: contract.Transient,
				Status:   res.StatusCode,
				Message:  fmt.Sprintf("listing models returned HTTP status %d", res.StatusCode),
				Raw:      httpsend.ErrorBody(body),
				Protocol: modellist.FailureProtocol,
			}
			httpsend.RedactFailureAll(f, keys, proxies...)
			return nil, f
		}
		if readErr != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, fmt.Errorf("codex: list models: %w", cerr)
			}
			return nil, fmt.Errorf("codex: list models: %w", httpsend.RedactErrAll(readErr, keys, proxies...))
		}
		names, perr := modellist.ParseCodex(body)
		if perr != nil {
			return nil, fmt.Errorf("codex: list models: %w", httpsend.RedactErrAll(perr, keys, proxies...))
		}
		if len(names) > modellist.MaxNames {
			return nil, fmt.Errorf("codex: list models: the model list has more than %d models", modellist.MaxNames)
		}
		return modellist.Listed(modellist.Filter(names)), nil
	}
	return nil, errors.New("codex: list models retry exhausted")
}
