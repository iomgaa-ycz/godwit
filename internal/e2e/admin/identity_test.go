package admin_test

import (
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

var seedAdminHash = sync.OnceValues(func() (string, error) {
	return store.HashPassword("test-password-1")
})

func seedAdmin(t *testing.T, st *store.Store) (token string) {
	t.Helper()
	hash, err := seedAdminHash()
	if err != nil {
		t.Fatal(err)
	}
	actor := store.AuditActor{AuthMethod: store.AuthCLIOffline}
	user, err := st.InitFirstAdminWithHash("admin", hash, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, _, err = st.CreateToken(user.ID, "e2e", nil, nil, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func memoryAdmin(t *testing.T) (st *store.Store, token string) {
	t.Helper()
	st = store.OpenMemory()
	return st, seedAdmin(t, st)
}

func openAdmin(t *testing.T, dir string) (st *store.Store, token string) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	return st, seedAdmin(t, st)
}
