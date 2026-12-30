package main

import (
	"log/slog"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func pricingConfig(rt *pluginrt.Runtime, accounts *account.Table) admin.PricingConfig {
	return admin.PricingConfig{
		Table: func(read func(pricingapi.Table)) bool {
			set, release := rt.Acquire()
			defer release()
			value, _ := set.Service(pricingapi.ServiceTable)
			table, ok := value.(pricingapi.Table)
			if ok {
				read(table)
			}
			return ok
		},
		Accounts: func() []string {
			all := accounts.Accounts()
			ids := make([]string, len(all))
			for i, a := range all {
				ids[i] = a.ID
			}
			return ids
		},
	}
}

func warnUnknownPricedAccounts(log *slog.Logger, pricing admin.PricingConfig) {
	defer func() {
		if recover() != nil {
			log.Error("reading the price table failed; the accounts it names are not checked")
		}
	}()
	pricing.Table(func(t pricingapi.Table) {
		for _, id := range pricing.Unmatched(t.State(time.Now())) {
			log.Warn("pricing configuration names an account that does not exist", "account", redact.ManagementSecrets(id))
		}
	})
}
