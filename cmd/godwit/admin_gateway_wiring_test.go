package main

import (
	"strings"
	"testing"
)

func TestRunAnswersTheGatewayReadsThroughTheRealWiring(t *testing.T) {
	s := serveAdmin(t, "")
	for _, name := range []string{"status", "config", "plugins", "capabilities"} {
		a := s.fetch(t, "GET", "/admin/v1/"+name, s.bearer)
		if a.status != 200 || !strings.HasPrefix(a.body, "{") {
			t.Fatalf("%s: %d %s", name, a.status, a.body)
		}
	}
}
