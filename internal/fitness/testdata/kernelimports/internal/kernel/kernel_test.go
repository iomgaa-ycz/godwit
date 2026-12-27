package kernel

import (
	"testing"

	"example.com/kernelimports/plugins/upstream/testonly"
)

func TestName(t *testing.T) {
	if Name() == testonly.Name {
		t.Fatal("names collide")
	}
}
