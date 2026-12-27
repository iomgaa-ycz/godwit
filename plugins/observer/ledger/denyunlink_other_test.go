//go:build !linux || !amd64

package ledger

import "testing"

func withDeniedUnlink(t *testing.T, _ func()) {
	t.Helper()
	t.Skip("denying unlinkat needs the linux/amd64 seccomp helper")
}
