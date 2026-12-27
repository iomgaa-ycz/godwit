package account

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQuotaBalancesMergeRestoreAndCopies(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	balances := []contract.QuotaBalance{{Currency: "USD", Total: "001.2300", Granted: "0", ToppedUp: "1.2300"}, {Currency: "CNY", Total: "2", Granted: "1", ToppedUp: "1"}}
	q := contract.QuotaSignal{ObservedAt: t0, Complete: true, Balances: slices.Clone(balances), Windows: []contract.QuotaWindow{{Name: "balance", Used: 100}}}
	if err := tb.Quota("a", gen1, q); err != nil {
		t.Fatal(err)
	}
	q.Balances[0].Total = "changed"
	if !slices.Equal(tb.Snapshot(t0).Quotas[0].Balances, balances) {
		t.Fatal("signal aliases saved balance")
	}
	for _, tc := range []struct {
		name string
		sig  contract.QuotaSignal
		bad  bool
	}{
		{"partial", contract.QuotaSignal{ObservedAt: t0.Add(time.Minute), Windows: []contract.QuotaWindow{{Name: "balance", Used: 0}}, Balances: []contract.QuotaBalance{{Currency: "EUR", Total: "9", Granted: "0", ToppedUp: "9"}}}, false},
		{"older complete", contract.QuotaSignal{ObservedAt: t0, Complete: true}, false},
		{"invalid complete", contract.QuotaSignal{ObservedAt: t0.Add(2 * time.Minute), Complete: true, Balances: []contract.QuotaBalance{{Currency: "EUR", Total: "bad"}}}, true},
	} {
		reading, err := tb.QuotaReading("a", gen1, tc.sig)
		if (err != nil) != tc.bad {
			t.Fatal(tc.name, err)
		}
		if reading != nil {
			reading.Balances[0].Total = "changed"
		}
		if !slices.Equal(tb.Snapshot(t0).Quotas[0].Balances, balances) {
			t.Fatal(tc.name, "lost balance")
		}
	}
	state := tb.Snapshot(t0)
	state.Quotas[0].Balances[0].Total = "changed"
	statuses := tb.AdminStatuses()
	statuses[0].Quota.Balances[0].Total = "changed"
	if !slices.Equal(tb.Snapshot(t0).Quotas[0].Balances, balances) {
		t.Fatal("public snapshots alias balance")
	}
	saved := tb.Snapshot(t0)
	restored := newTable(t, acct("a", "m"))
	restored.Restore(saved, t0)
	if !reflect.DeepEqual(restored.Snapshot(t0).Quotas, saved.Quotas) {
		t.Fatal("restore lost balance")
	}
	saved.Quotas[0].Balances[0].Total = "changed"
	if !slices.Equal(restored.Snapshot(t0).Quotas[0].Balances, balances) {
		t.Fatal("restore aliases input")
	}
	if _, err := restored.ClearCooldowns("a", gen1); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(restored.AdminStatuses()[0].Quota.Balances, balances) {
		t.Fatal("manual clear lost balance")
	}

	<-tb.Changed()
	q = contract.QuotaSignal{ObservedAt: t0.Add(time.Minute), Complete: true, Balances: balances[1:]}
	if err := tb.Quota("a", gen1, q); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tb.Changed():
	default:
		t.Fatal("balance-only change did not notify")
	}
	if !slices.Equal(tb.Snapshot(t0).Quotas[0].Balances, balances[1:]) {
		t.Fatal("complete did not replace balance")
	}
	q.Balances = nil
	if err := tb.Quota("a", gen1, q); err != nil {
		t.Fatal(err)
	}
	if len(tb.Snapshot(t0).Quotas[0].Balances) != 0 {
		t.Fatal("empty complete did not clear balance")
	}
}
