package account

import (
	"encoding/json"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type QuotaAccount struct {
	Account           contract.UpstreamAccount
	Generation        uint64
	GenerationStarted time.Time

	RawSettings json.RawMessage
}

func (t *Table) QuotaAccounts() []QuotaAccount {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]QuotaAccount, 0, len(t.entries))
	for _, e := range t.entries {
		if e.acct.Template {
			continue
		}
		out = append(out, QuotaAccount{Account: contract.UpstreamAccount{
			ID: e.acct.ID, Adapter: e.acct.Adapter, Credential: e.acct.Credential,
			Settings: e.settings, Proxy: e.acct.Proxy,
		}, Generation: t.gens[e.acct.ID], GenerationStarted: e.generationStarted, RawSettings: e.acct.Settings})
	}
	return out
}
