package pricing

import (
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const ID = "pricing"

type environment struct {
	now     func() time.Time
	after   func(time.Duration) <-chan time.Time
	client  *http.Client
	builtin func() (Snapshot, error)
	catalog feedRules
	rates   feedRules
	domains *registry
}

func init() {
	contract.Register(newEnvironment().manifest())
}

func newEnvironment() *environment {
	return &environment{
		now: time.Now, after: time.After, builtin: Builtin, domains: newRegistry(),
		client:  &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true, ForceAttemptHTTP2: true}},
		catalog: feedRules{timeout: 30 * time.Second, limit: 64 << 20, maxAge: 24 * time.Hour, retryAfter: refreshEvery},
		rates:   feedRules{timeout: 15 * time.Second, limit: 1 << 20, maxAge: 12 * time.Hour, retryAfter: 10 * time.Minute},
	}
}

func (e *environment) manifest() contract.Manifest {
	return contract.Manifest{
		ID: ID, Slots: []string{"meter"}, Builtin: true,
		Requires: []string{pricingapi.ServiceCostsWriter, pricingapi.ServiceOverrides}, Provides: []string{pricingapi.ServiceTable},
		Apply: func(ctx contract.Ctx) error { return apply(e, ctx) },
	}
}
