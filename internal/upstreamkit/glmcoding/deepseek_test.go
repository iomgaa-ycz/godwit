package glmcoding

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestDeepSeekConversion(t *testing.T) {
	at := time.Unix(1800000000, 0)
	const balances = `[{"currency":"USD","total_balance":"0001.2300","granted_balance":"0.00","topped_up_balance":"1.2300"},{"currency":"CNY","total_balance":"-0.01","granted_balance":"0","topped_up_balance":"-0.01"}]`
	want := []contract.QuotaBalance{{Currency: "USD", Total: "0001.2300", Granted: "0.00", ToppedUp: "1.2300"}, {Currency: "CNY", Total: "-0.01", Granted: "0", ToppedUp: "-0.01"}}
	for _, available := range []string{"true", "false"} {
		q, err := convertDeepSeek([]byte(`{"is_available":`+available+`,"balance_infos":`+balances+`}`), at)
		if err != nil || !q.Complete || !q.ObservedAt.Equal(at) || !reflect.DeepEqual(q.Balances, want) {
			t.Fatal(q, err)
		}
		if available == "true" {
			if len(q.Windows) != 0 {
				t.Fatal(q)
			}
		} else if !reflect.DeepEqual(q.Windows, []contract.QuotaWindow{{Name: "balance", Used: 100}}) {
			t.Fatal(q)
		}
	}
	for _, bad := range []string{
		`{}`, `null`, `not JSON`, `{"balance_infos":[]}`, `{"is_available":null,"balance_infos":[]}`, `{"is_available":"true","balance_infos":[]}`, `{"is_available":1,"balance_infos":[]}`, `{"is_available":true}`, `{"is_available":true,"balance_infos":null}`, `{"is_available":true,"balance_infos":{}}`, `{"is_available":true,"balance_infos":false}`, `{"is_available":true,"balance_infos":[{}]}`,
		`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":1,"granted_balance":"0","topped_up_balance":"1"}]}`,
		`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"1e2","granted_balance":"0","topped_up_balance":"100"}]}`,
	} {
		if q, err := convertDeepSeek([]byte(bad), at); err == nil || !reflect.DeepEqual(q, contract.QuotaSignal{}) {
			t.Fatalf("accepted bad balance: %+v %v", q, err)
		}
	}
	if q, err := convertDeepSeek([]byte(`{"is_available":true,"balance_infos":[]}`), at); err != nil || !q.Complete || len(q.Balances) != 0 {
		t.Fatal(q, err)
	}
}

func TestDeepSeekQuerySafeErrors(t *testing.T) {
	const key = "bal-ph"
	acct := contract.UpstreamAccount{Credential: contract.NewCredential([]byte(key)), Proxy: "direct"}
	for _, response := range []string{`{"is_available":"` + key + `","balance_infos":[]}`, `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"` + key + `"}]}`} {
		c := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response)), Request: r}, nil
		})}
		if _, err := Query(t.Context(), c, "deepseek", "https://api.deepseek.com/v1", acct); err == nil || strings.Contains(err.Error(), key) {
			t.Fatal("unsafe conversion error", err)
		}
	}
	c := &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection echoed " + key) })}
	if _, err := Query(t.Context(), c, "deepseek", "https://api.deepseek.com/v1", acct); err == nil || strings.Contains(err.Error(), key) {
		t.Fatal("unsafe transport error", err)
	}
	c.Transport = quotaTransport(func(*http.Request) (*http.Response, error) { t.Fatal("missing key caused send"); return nil, nil })
	if _, err := Query(t.Context(), c, "deepseek", "https://api.deepseek.com/v1", contract.UpstreamAccount{}); err == nil {
		t.Fatal("missing key accepted")
	}
}
