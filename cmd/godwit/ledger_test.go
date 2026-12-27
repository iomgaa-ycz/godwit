package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type hostLedger struct{ query ledgerapi.Request }

func (s *hostLedger) Query(_ context.Context, _ ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
	s.query = q
	return ledgerapi.Result{Total: 42}, nil
}

func TestHostLedgerLookup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		value     any
		provide   bool
		available bool
	}{{"missing", nil, false, false}, {"wrong type", 42, true, false}, {"query", &hostLedger{}, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			log := slog.New(slog.DiscardHandler)
			m := contract.Manifest{ID: "host-ledger-test", Slots: []string{}, Provides: []string{ledgerapi.ServiceName}, Apply: func(c contract.Ctx) error {
				if err := c.Provide(ledgerapi.ServiceName, tc.value); err != nil {
					return errors.Join(errors.New("provide host test"), err)
				}
				return nil
			}}
			rt, err := pluginrt.New([]contract.Manifest{m}, hook.NewGuard(log), log, ledgerapi.ServiceName)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			if tc.provide {
				if err := rt.Reconcile([]pluginrt.Entry{{ID: m.ID}}); err != nil {
					t.Fatal(err)
				}
			}
			q := ledgerapi.Request{Kind: "calls", Offset: 7}
			result, err := queryLedger(rt, q)
			if !tc.available {
				if !errors.Is(err, errLedgerUnavailable) {
					t.Fatalf("unavailable error %v", err)
				}
				return
			}
			if err != nil || result.Total != 42 || tc.value.(*hostLedger).query != q {
				t.Fatalf("result %+v error %v", result, err)
			}
		})
	}
}
