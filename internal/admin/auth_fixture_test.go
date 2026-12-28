package admin

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	fixtureUsername       = "admin"
	fixturePassword       = "test-password-1"
	wrongPassword         = "wrong-password-1"
	fixtureBootstrapToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

var fixtureHashOnce = sync.OnceValues(func() (string, error) {
	return store.HashPassword(fixturePassword)
})

func fixtureHash(t *testing.T) string {
	t.Helper()
	hash, err := fixtureHashOnce()
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func fixtureStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	st := store.OpenMemory()
	at := time.Unix(1, 0)
	st.SetBootstrapTokenForTest(fixtureBootstrapToken, at.Add(time.Minute))
	user, err := st.BootstrapWithHash(fixtureBootstrapToken, fixtureUsername, fixtureHash(t), at)
	if err != nil {
		t.Fatal(err)
	}
	return st, issueToken(t, st, user.ID, nil, nil, at)
}

func issueToken(t *testing.T, st *store.Store, userID string, permissions []string, expires *time.Time, at time.Time) string {
	t.Helper()
	key, _, err := st.CreateToken(userID, "fixture", permissions, expires, store.AuditActor{UserID: userID, AuthMethod: store.AuthSession}, at)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func fixtureUser(t *testing.T, h *Handler) store.User {
	t.Helper()
	user, ok := h.store.UserByUsername(fixtureUsername)
	if !ok {
		t.Fatal("no fixture administrator")
	}
	return user
}

func signInAs(username, password string) string {
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		panic(err)
	}
	return string(body)
}

func signInBody(password string) string { return signInAs(fixtureUsername, password) }

func mustChangeToken(t *testing.T, st *store.Store) string {
	t.Helper()
	at := time.Unix(1, 0)
	user, err := st.CreateUser("invited", fixturePassword, store.RoleAdmin, store.AuditActor{AuthMethod: store.AuthCLIOffline}, at)
	if err != nil {
		t.Fatal(err)
	}
	return issueToken(t, st, user.ID, nil, nil, at)
}
