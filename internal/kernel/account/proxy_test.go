package account

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProxyValueContract(t *testing.T) {
	for _, value := range []string{"", "direct", "http://proxy.test:80", "https://proxy.test:443/", "socks5://proxy.test:1080", "socks5h://[::1]:1080", "http://user@proxy.test:1", "http://user:pass@proxy.test:65535"} {
		if err := CheckProxy(value); err != nil {
			t.Errorf("valid value rejected: %v", err)
		}
	}
	for _, value := range []string{" direct", "direct ", "Direct", "none", "proxy.test:8080", "http://:8080", "http://proxy.test", "http://proxy.test:0", "http://proxy.test:65536", "http://proxy.test:nope", "ftp://user:pass@proxy.test:8080", "http://proxy.test:8080/path", "http://proxy.test:8080/%2f", "http://proxy.test:8080?", "http://proxy.test:8080#", "user:pass@proxy.test:8080"} {
		err := CheckProxy(value)
		if err == nil {
			t.Errorf("invalid value accepted: %q", value)
			continue
		}

		for _, piece := range []string{value, "http:", "ftp", "proxy.test", "8080", "65536", "user", "pass", "Direct", "none"} {
			if strings.Contains(err.Error(), piece) {
				t.Errorf("validation echoed %q", piece)
			}
		}
	}
}

func TestProxyValidationIsTransactionalAndAggregated(t *testing.T) {
	accts := []Account{{ID: "first", Adapter: "up", Models: []string{"m"}, Proxy: "direct"}, {ID: "second", Adapter: "up", Models: []string{"m"}}}
	table, err := New(accts)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := table.Candidates("m", time.Now(), nil, nil)
	accts[0].Proxy = "user:pass@proxy.test:1234"
	accts[1].Proxy = "https://proxy.test"
	for _, startup := range []bool{true, false} {
		if startup {
			_, err = New(accts)
		} else {
			_, err = NewPlan(accts, func(string, json.RawMessage) (any, error) { return nil, nil })
		}
		if err == nil {
			t.Fatal("invalid list accepted")
		}
		for _, id := range []string{"first", "second", "proxy"} {
			if !strings.Contains(err.Error(), id) {
				t.Errorf("missing %s: %v", id, err)
			}
		}
		for _, piece := range []string{"user", "pass", "proxy.test", "1234", "https:"} {
			if strings.Contains(err.Error(), piece) {
				t.Errorf("echo %s", piece)
			}
		}
	}
	after, _ := table.Candidates("m", time.Now(), nil, nil)
	if after[0].Generation != before[0].Generation || after[0].Account.Proxy != "direct" {
		t.Fatal("rejected plan changed account")
	}
	accts = table.Accounts()
	accts[0].Proxy = "http://proxy.test:3128"
	plan, err := NewPlan(accts, func(string, json.RawMessage) (any, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	table.Apply(plan)
	after, _ = table.Candidates("m", time.Now(), nil, nil)
	if after[0].Generation <= before[0].Generation || after[1].Generation != before[1].Generation {
		t.Fatal("proxy identity generations")
	}
}
