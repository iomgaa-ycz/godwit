package main

import (
	"context"
	"fmt"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var errLedgerUnavailable = admin.ErrLedgerUnavailable

func ledgerQuery(rt *pluginrt.Runtime) admin.LedgerQuery {
	return func(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
		set, release := rt.Acquire()
		defer release()
		value, ok := set.Service(ledgerapi.ServiceName)
		service, typed := value.(ledgerapi.Service)
		if !ok || !typed {
			return ledgerapi.Result{}, errLedgerUnavailable
		}
		result, err := service.Query(ctx, qctx, q)
		if err != nil {
			return result, fmt.Errorf("query ledger: %w", err)
		}
		return result, nil
	}
}

func queryLedger(rt *pluginrt.Runtime, q ledgerapi.Request) (ledgerapi.Result, error) {
	return ledgerQuery(rt)(context.Background(), ledgerapi.QueryContext{}, q)
}
