package chat_test

import (
	"context"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestAccountWithoutBaseURL(t *testing.T) {
	missing := account1("a1", "", upKey)
	missing.Settings = []byte(`{}`)
	unknownField := account1("a1", "http://127.0.0.1:1/v1", upKey)
	unknownField.Settings = []byte(`{"base_url":"http://127.0.0.1:1/v1","base_uri":"x"}`)
	unreadable := templateAccount("tpl", "")
	unreadable.Settings = []byte(`{"base_url":"not a url"}`)
	noAdapter := account1("a1", "http://127.0.0.1:1/v1", upKey)
	noAdapter.Adapter = "no-such-adapter"

	withUser := account1("a1", "http://user-e2e:pw-e2e@127.0.0.1:1/v1", upKey)
	withQuery := account1("a1", "http://127.0.0.1:1/v1?q=tok-q-e2e", upKey)
	withFragment := account1("a1", "http://127.0.0.1:1/v1#frag-e2e", upKey)
	for _, tc := range []struct {
		name string
		acct account.Account
		want string

		leak string
	}{
		{"no base_url", missing, "base_url", ""},
		{"a field the adapter does not know", unknownField, "base_uri", ""},
		{"a template account, with an address that is not one", unreadable, "base_url", ""},
		{"an adapter that is not in the plugin set", noAdapter, "no-such-adapter", ""},
		{"an address with a user name and password", withUser, "base_url", "pw-e2e"},
		{"an address with a query string", withQuery, "base_url", "tok-q-e2e"},
		{"an address with a fragment", withFragment, "base_url", "frag-e2e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &world{t: t, logs: &logBuf{}, m: &meter{}, obs: &observer{}}
			err := w.plugins(options{accounts: []account.Account{tc.acct}})
			defer func() {
				if err := w.rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			if err == nil {
				t.Fatal("engine.New succeeded; want it to refuse the account")
			}
			if msg := err.Error(); !strings.Contains(msg, tc.acct.ID) || !strings.Contains(msg, tc.want) || strings.Contains(msg, upKey) ||
				(tc.leak != "" && strings.Contains(msg, tc.leak)) {
				t.Fatalf("engine.New: %v; want an error that names account %q and %q and holds no credential or part of the address", err, tc.acct.ID, tc.want)
			}
		})
	}
}
