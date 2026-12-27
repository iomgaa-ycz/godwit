package kernel

import (
	"testing"

	"example.com/irimports/internal/ir/beta"
)

func TestName(t *testing.T) {
	if Name() == beta.Name {
		t.Fatal("names collide")
	}
}
