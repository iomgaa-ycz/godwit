package admin

import (
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type stillWatch struct{}

func (stillWatch) Snapshot() engine.LiveSnapshot { return engine.LiveSnapshot{} }

func (stillWatch) Close() {}

func (*backend) WatchLive() engine.LiveWatch { return stillWatch{} }

func liveFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h, key, _ := adminFixture(t, false)
	switch strings.TrimSuffix(name, "_cookie") {
	case "live_full":
	case "live_stopping":
		h.StopStreams()
	default:
		t.Fatalf("unknown live fixture %q", name)
	}
	return h, key
}
