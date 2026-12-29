package authapi

import "github.com/iomgaa-ycz/godwit/internal/admin/store"

const (
	AdminAuthSnapshotService = "admin.auth_snapshot"
	StoredKeysService        = "auth.stored_keys"
)

type AdminAuthSnapshot interface {
	AuthSnapshot() *store.AuthSnapshot
}
