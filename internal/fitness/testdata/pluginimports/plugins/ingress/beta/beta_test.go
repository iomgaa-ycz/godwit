package beta_test

import (
	"testing"

	"example.com/pluginimports/plugins/upstream/alpha"
)

func TestName(t *testing.T) {
	if alpha.Name == "" {
		t.Fatal("empty")
	}
}
