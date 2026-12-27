package config

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestProxyConfigEntrances(t *testing.T) {
	for _, value := range []string{"", "direct", "https://proxy.test:8443/"} {
		encoded, _ := json.Marshal(value)
		cfg := cfgOK(t, cfgHead+"proxy: "+string(encoded)+"\n")
		if cfg.Options.Proxy != value {
			t.Fatal("global proxy lost")
		}
		for _, template := range []bool{false, true} {
			dir := acctDir(t)
			body, _ := json.Marshal(map[string]any{"adapter": "up", "models": []string{"m"}, "proxy": value, "template": template})
			path := acctPut(t, dir, "one.json", string(body))
			a, _, err := ReadAccount(path)
			if err != nil {
				t.Fatal(err)
			}
			if a.Proxy != value || a.Template != template {
				t.Fatal("account proxy lost")
			}
			if _, err := account.New([]account.Account{a}); err != nil {
				t.Fatal(err)
			}
		}
	}
	const bad = "misplaced-user:misplaced-secret@proxy.test:7890"
	_, msg := cfgErr(t, cfgHead+"proxy: "+bad+"\n")
	for _, part := range []string{bad, "misplaced-user", "misplaced-secret", "proxy.test", "7890"} {
		if strings.Contains(msg, part) {
			t.Errorf("global echo %q", part)
		}
	}
	dir := acctDir(t)
	path := acctPut(t, dir, "bad.json", `{"adapter":"up","models":["m"],"proxy":"`+bad+`"}`)
	a, _, err := ReadAccount(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = account.New([]account.Account{a}); err == nil {
		t.Fatal("startup accepted invalid proxy")
	}
}
