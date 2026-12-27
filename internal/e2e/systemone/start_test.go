package systemone_test

import (
	"context"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestAccountWithoutBaseURL(t *testing.T) {
	missing := account1("a1", "", upKey)
	missing.Settings = []byte(`{}`)
	w := &world{t: t, logs: &logBuf{}, m: &meter{}, obs: &observer{}}
	err := w.plugins(options{accounts: []account.Account{missing}})
	defer func() {
		if err := w.rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err == nil {
		t.Fatal("engine.New succeeded; want it to refuse the account")
	}
	if msg := err.Error(); !strings.Contains(msg, missing.ID) || !strings.Contains(msg, "base_url") || strings.Contains(msg, upKey) {
		t.Fatalf("engine.New: %v; want an error that names account %q and base_url and holds no credential", err, missing.ID)
	}
}
