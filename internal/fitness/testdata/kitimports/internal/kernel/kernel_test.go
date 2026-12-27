package kernel

import (
	"testing"

	"example.com/kitimports/internal/upstreamkit/beta"
)

func TestName(t *testing.T) {
	if Name() == beta.Name {
		t.Fatal("names collide")
	}
}
