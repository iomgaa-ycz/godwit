package beta_test

import (
	"testing"

	"example.com/irimports/internal/ir/gamma"
)

func TestName(t *testing.T) {
	if gamma.Name == "" {
		t.Fatal("empty")
	}
}
