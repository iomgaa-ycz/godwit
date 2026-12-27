package admintest

import "testing"

func TestResolve(t *testing.T) {
	patterns := []string{"/v/accounts", "/v/accounts/{id}", "/v/accounts/create", "/v/things/{id}/parts/{part}", "/v/things/{id}/parts/x"}
	for path, want := range map[string]string{
		"/v/accounts":           "/v/accounts",
		"/v/accounts?x=1":       "/v/accounts",
		"/v/accounts/a":         "/v/accounts/{id}",
		"/v/accounts/a?x=1&y=2": "/v/accounts/{id}",
		"/v/accounts/create":    "/v/accounts/create",
		"/v/things/q/parts/x":   "/v/things/{id}/parts/x",
		"/v/things/q/parts/y":   "/v/things/{id}/parts/{part}",
		"/v/accounts/a%2Fb":     "/v/accounts/{id}",
	} {
		got, ok := Resolve(patterns, path)
		if !ok || got != want {
			t.Fatalf("%s: %q %v, want %q", path, got, ok, want)
		}
	}
	for _, path := range []string{"/v/accounts/", "/v/accounts/a/b", "/v/nothing", "/v/things//parts/x", ""} {
		if got, ok := Resolve(patterns, path); ok {
			t.Fatalf("%s resolved to %q", path, got)
		}
	}
}
