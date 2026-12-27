package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/modellist"
)

var _ contract.ModelLister = (*adapter)(nil)

func (a *adapter) ListModels(ctx context.Context, account contract.UpstreamAccount) ([]contract.ListedModel, error) {
	set, ok := account.Settings.(accountSettings)
	if !ok {
		return nil, internal("account "+account.ID, fmt.Errorf("account settings are %T, not parsed Messages settings", account.Settings))
	}
	if account.Credential.IsZero() {
		return nil, internal("account "+account.ID, errors.New("the account has no key"))
	}
	key := account.Credential
	base := set.BaseURL + "/v1/models?limit=" + fmt.Sprint(modellist.PageLimit)
	client := modellist.NoRedirect(a.client)
	next := func(ctx context.Context, after string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, modellist.PageURL(base, after), nil)
		if err != nil {
			return nil, internal("build the model list request", err)
		}
		host := strings.ToLower(req.URL.Hostname())
		official := host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com")
		if official || set.AuthHeader != "bearer" {
			req.Header.Set("x-api-key", string(key.Reveal()))
		}
		if !official && set.AuthHeader != "x-api-key" {
			req.Header.Set("Authorization", "Bearer "+string(key.Reveal()))
		}
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("Accept", "application/json")
		req = httpsend.WithProxy(req, account.Proxy)
		res, err := client.Do(req)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, fmt.Errorf("%s: list models: %w", ID, cerr)
			}
			return nil, fmt.Errorf("%s: list models: %w", ID, httpsend.ConnectionFailure(err, key, httpsend.Proxies(req)...))
		}
		return res, nil
	}
	names, err := modellist.Collect(ctx, modellist.PageBytes, []contract.Credential{key}, next)
	if err != nil {
		return nil, fmt.Errorf("%s: list models: %w", ID, err)
	}
	return modellist.Listed(modellist.Filter(names)), nil
}
