package systemone_test

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallerKeyInAnyHeader(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    req
	}{
		{"an old token in Authorization, the key in x-api-key", req{key: "tok-stale-old", header: map[string]string{"x-api-key": callerKey}}},
		{"the key in X-Godwit-Key alone", req{header: map[string]string{contract.HeaderKey: callerKey}}},
		{"an old token in X-Godwit-Key, the key in Authorization", req{key: callerKey, header: map[string]string{contract.HeaderKey: "tok-stale-old"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := replying(t, http.StatusOK, okReply(t))
			w := worldOn(t, u)
			tc.q.body = okRequest(t)
			r := w.send(tc.q)
			if r.status != http.StatusOK {
				t.Fatalf("status %d, want 200; body %s", r.status, r.body)
			}
			if u.count() != 1 {
				t.Fatalf("the upstream got %d requests, want 1", u.count())
			}
			w.wantFailures()
		})
	}
	t.Run("only keys that are not known", func(t *testing.T) {
		u := replying(t, http.StatusOK, okReply(t))
		w := worldOn(t, u)
		r := w.send(req{body: okRequest(t), key: "tok-stale-old", header: map[string]string{"x-api-key": "tok-stale-2", contract.HeaderKey: "tok-stale-3"}})
		wantError(t, r, http.StatusUnauthorized, "api_error")
		if u.count() != 0 {
			t.Fatalf("the upstream got %d requests, want 0", u.count())
		}
		w.wantFailures(contract.OutcomeRefused)
	})
}

func TestAuthSeesNoCredentialHeaders(t *testing.T) {
	u := replying(t, http.StatusOK, okReply(t))
	w := worldOnWith(t, u, options{authCfg: projectAuthConfig})
	r := w.send(req{body: okRequest(t), key: "tok-stale-old", header: map[string]string{
		"x-api-key": callerKey, contract.HeaderKey: callerKey,
		"X-Session-Id": "sess-1", contract.HeaderProject: "p1", "X-Forwarded-User": "someone",
	}})
	if r.status != http.StatusOK {
		t.Fatalf("status %d, want 200; body %s", r.status, r.body)
	}
	seen := w.spy.envelopes()
	if len(seen) != 1 {
		t.Fatalf("auth was given %d envelopes, want 1", len(seen))
	}
	env := seen[0]
	for _, name := range []string{"Authorization", "X-Api-Key", contract.HeaderKey} {
		if v := env.Header.Values(name); len(v) != 0 {
			t.Errorf("the envelope's header has %s", name)
		}
	}
	for name, want := range map[string]string{"X-Session-Id": "sess-1", contract.HeaderProject: "p1", "X-Forwarded-User": "someone"} {
		if got := env.Header.Get(name); got != want {
			t.Errorf("the envelope's %s is %q, want %q", name, got, want)
		}
	}

	if len(env.Keys) != 2 || string(env.Keys[0].Reveal()) != callerKey || string(env.Keys[1].Reveal()) != "tok-stale-old" {
		t.Errorf("the envelope has %d keys, want the Godwit key and the old token in that order", len(env.Keys))
	}
}
