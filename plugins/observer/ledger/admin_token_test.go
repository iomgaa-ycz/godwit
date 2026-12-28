package ledger

import (
	"net/http"
	"sync"
	"testing"
	"time"

	adminstore "github.com/iomgaa-ycz/godwit/internal/admin/store"
)

var ledgerAdminHash = sync.OnceValues(func() (string, error) {
	return adminstore.HashPassword("test-password-1")
})

func adminState(tb testing.TB) (st *adminstore.Store, authorize func(http.Handler) http.Handler) {
	tb.Helper()
	st = adminstore.OpenMemory()
	hash, err := ledgerAdminHash()
	if err != nil {
		tb.Fatal(err)
	}
	actor := adminstore.AuditActor{AuthMethod: adminstore.AuthCLIOffline}
	user, err := st.InitFirstAdminWithHash("admin", hash, actor, time.Now())
	if err != nil {
		tb.Fatal(err)
	}
	token, _, err := st.CreateToken(user.ID, "ledger", nil, nil, actor, time.Now())
	if err != nil {
		tb.Fatal(err)
	}
	return st, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			next.ServeHTTP(w, r)
		})
	}
}
