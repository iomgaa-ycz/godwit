package kernel

import (
	"testing"

	"example.com/ingresskitimports/internal/ingresskit/beta"
)

func TestName(t *testing.T) {
	if Name() == beta.Name {
		t.Fatal("names collide")
	}
}
