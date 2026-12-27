package contract_test

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQuotaBalanceValidation(t *testing.T) {
	for _, amount := range []string{"0", "00.0100", "12345678901234567890.123456789", "-0.01"} {
		q := contract.QuotaSignal{ObservedAt: time.Now(), Balances: []contract.QuotaBalance{{Currency: "CNY", Total: amount, Granted: amount, ToppedUp: amount}}}
		if err := contract.ValidateQuota(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, amount := range []string{"", " 1", "1 ", "NaN", "Inf", "1e2", "+1", ".1", "1.", "--1", "1/2"} {
		for _, field := range []string{"total", "granted", "topped_up"} {
			b := contract.QuotaBalance{Currency: "USD", Total: "1", Granted: "0", ToppedUp: "1"}
			switch field {
			case "total":
				b.Total = amount
			case "granted":
				b.Granted = amount
			case "topped_up":
				b.ToppedUp = amount
			}
			if err := contract.ValidateQuota(contract.QuotaSignal{ObservedAt: time.Now(), Balances: []contract.QuotaBalance{b}}); err == nil {
				t.Errorf("accepted %s in %s", amount, field)
			}
		}
	}
	for _, currency := range []string{"", " \t"} {
		if err := contract.ValidateQuota(contract.QuotaSignal{ObservedAt: time.Now(), Balances: []contract.QuotaBalance{{Currency: currency, Total: "1", Granted: "0", ToppedUp: "1"}}}); err == nil {
			t.Fatal("blank currency accepted")
		}
	}
}
