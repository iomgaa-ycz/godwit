package main

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	testAdminName     = "admin"
	testAdminPassword = "test-password-1"
)

var testAdminHash = sync.OnceValues(func() (string, error) {
	return store.HashPassword(testAdminPassword)
})

func adminConfig(t *testing.T) (yaml, token string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	token = issueAdminToken(t, st)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return adminStateYAML(dir), token
}

func adminStateYAML(dir string) string { return fmt.Sprintf("admin:\n  state_dir: %q\n", dir) }

func issueAdminToken(t *testing.T, st *store.Store) string {
	t.Helper()
	hash, err := testAdminHash()
	if err != nil {
		t.Fatal(err)
	}
	actor := store.AuditActor{AuthMethod: store.AuthCLIOffline}
	user, err := st.InitFirstAdminWithHash(testAdminName, hash, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := st.CreateToken(user.ID, "test", nil, nil, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}
