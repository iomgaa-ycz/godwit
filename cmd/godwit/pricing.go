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

func serviceOf[T any](set *pluginrt.Set, name string) (service T, ok bool) {
	value, _ := set.Service(name)
	service, ok = value.(T)
	return service, ok
}

func readService[T any](rt *pluginrt.Runtime, name string, read func(T)) bool {
	set, release := rt.Acquire()
	defer release()
	service, ok := serviceOf[T](set, name)
	if ok {
		read(service)
	}
	return ok
}

func pricingConfig(rt *pluginrt.Runtime, accounts *account.Table) admin.PricingConfig {
	return admin.PricingConfig{
		Table: func(read func(pricingapi.Table)) bool { return readService(rt, pricingapi.ServiceTable, read) },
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
