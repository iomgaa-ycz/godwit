//go:build linux && amd64

package ledger

import (
	"testing"

	"golang.org/x/sys/unix"
)

func withDeniedUnlink(t *testing.T, run func()) {
	t.Helper()
	withDeniedSyscall(t, unix.SYS_UNLINKAT, run)
}
