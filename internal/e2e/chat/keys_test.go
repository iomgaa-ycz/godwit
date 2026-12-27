package chat_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func okUpstream(t *testing.T) *upstream {
	t.Helper()
	sample := readSample(t, "glm_nonstream.json")
	return newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, http.StatusOK, string(sample))
	})
}

func TestCallerKeyInAnyHeader(t *testing.T) {
	for _, tc := range []struct {
		name string
		hdr  map[string]string
	}{
		{"an old token in Authorization, the key in x-api-key", map[string]string{"Authorization": "Bearer tok-stale-old", "x-api-key": callerKey}},
		{"the key in X-Godwit-Key alone", map[string]string{contract.HeaderKey: callerKey}},
		{"an old token in X-Godwit-Key, the key in Authorization", map[string]string{contract.HeaderKey: "tok-stale-old", "Authorization": "Bearer " + callerKey}},
		{"an old token in Authorization, the key in x-goog-api-key", map[string]string{"Authorization": "Bearer tok-stale-old", "x-goog-api-key": callerKey}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := okUpstream(t)
			w := worldOn(t, u, options{})
			r := w.callHeaders(request(false, ""), tc.hdr)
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
		u := okUpstream(t)
		w := worldOn(t, u, options{})
		r := w.callHeaders(request(false, ""), map[string]string{"Authorization": "Bearer tok-stale-old", "x-api-key": "tok-stale-2", contract.HeaderKey: "tok-stale-3"})
		if r.status != http.StatusUnauthorized || u.count() != 0 {
			t.Fatalf("status %d, the upstream got %d requests; want 401 and none", r.status, u.count())
		}
		w.wantFailures(contract.OutcomeRefused)
	})
}

func TestAuthSeesNoCredentialHeaders(t *testing.T) {
	t.Run("an ordinary call", func(t *testing.T) {
		u := okUpstream(t)
		w := worldOn(t, u, options{authCfg: byokAuthConfig})
		r := w.callHeaders(request(false, ""), map[string]string{
			"Authorization": "Bearer tok-stale-old", "x-api-key": byokKey, contract.HeaderKey: byokKey,
			"X-Session-Id": "sess-1", contract.HeaderProject: "p1", "X-Forwarded-User": "someone",
		})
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

		if len(env.Keys) != 2 || string(env.Keys[0].Reveal()) != byokKey || string(env.Keys[1].Reveal()) != "tok-stale-old" {
			t.Errorf("the envelope has %d keys, want the Godwit key and the old token in that order", len(env.Keys))
		}
		if !env.UpstreamKey.IsZero() {
			t.Error("the envelope has an upstream key")
		}
	})
	t.Run("a call that brings its own key", func(t *testing.T) {
		u := okUpstream(t)
		w := byokWorld(t, neverCalled(t, "the pool"), u, nil)
		r := w.callHeaders(request(false, ""), with(byokHeaders(), "X-Session-Id", "sess-1"))
		if r.status != http.StatusOK {
			t.Fatalf("status %d, want 200; body %s", r.status, r.body)
		}
		seen := w.spy.envelopes()
		if len(seen) != 1 {
			t.Fatalf("auth was given %d envelopes, want 1", len(seen))
		}
		env := seen[0]
		if !env.UpstreamKey.IsZero() {
			t.Error("auth was given the caller's upstream key")
		}
		if len(env.Keys) != 1 || string(env.Keys[0].Reveal()) != byokKey {
			t.Errorf("the envelope has %d keys, want the Godwit key alone: the other one is the upstream's", len(env.Keys))
		}
		if v := env.Header.Values("Authorization"); len(v) != 0 {
			t.Error("the envelope's header has Authorization, which holds the upstream key")
		}
		if got := env.Header.Get("X-Session-Id"); got != "sess-1" {
			t.Errorf("the envelope's X-Session-Id is %q, want sess-1", got)
		}
	})
}

func TestProjectHeader(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     string
		project string
		status  int
		tags    map[string]string
	}{
		{"a project the key may use", byokKey, "p1", http.StatusOK, map[string]string{"team": "red", contract.TagProject: "p1"}},
		{"no project named", byokKey, "", http.StatusOK, map[string]string{"team": "red"}},
		{"a project the key may not use", byokKey, "p2", http.StatusForbidden, nil},
		{"a key with no projects", plainKey, "p1", http.StatusForbidden, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := okUpstream(t)
			w := worldOn(t, u, options{authCfg: byokAuthConfig})
			hdr := map[string]string{contract.HeaderKey: tc.key}
			if tc.project != "" {
				hdr[contract.HeaderProject] = tc.project
			}
			r := w.callHeaders(request(false, ""), hdr)
			if r.status != tc.status {
				t.Fatalf("status %d, want %d; body %s", r.status, tc.status, r.body)
			}
			if tc.status != http.StatusOK {

				if typ, code := gjson.GetBytes(r.body, "error.type").String(), gjson.GetBytes(r.body, "error.code").String(); typ != "permission_error" || code != "project_not_allowed" {
					t.Fatalf("error.type %q, error.code %q in %s; want permission_error, project_not_allowed", typ, code, r.body)
				}
				if u.count() != 0 {
					t.Fatalf("the upstream got %d requests, want 0", u.count())
				}
				w.wantFailures(contract.OutcomeRefused)
				return
			}
			w.finish()
			m := w.m.snapshot()
			if len(m.calls) != 1 {
				t.Fatalf("Reserve was given %d calls, want 1", len(m.calls))
			}
			got := m.calls[0].Caller.Tags
			if len(got) != len(tc.tags) {
				t.Fatalf("the caller's tags are %v, want %v", got, tc.tags)
			}
			for k, v := range tc.tags {
				if got[k] != v {
					t.Fatalf("the caller's tags are %v, want %v", got, tc.tags)
				}
			}
		})
	}
}

func TestProjectHeaderConcurrent(t *testing.T) {
	const n = 60
	projects := []string{"p1", "p2", ""}
	u := okUpstream(t)
	w := worldOn(t, u, options{authCfg: `{"keys":[{"id":"user-a","key":"` + byokKey + `","projects":["p1","p2"],"tags":{"team":"red"}}]}`})
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hdr := map[string]string{contract.HeaderKey: byokKey, "X-Session-Id": fmt.Sprintf("sess-%d", i)}
			if p := projects[i%len(projects)]; p != "" {
				hdr[contract.HeaderProject] = p
			}
			res, err := w.doHeaders(t.Context(), request(false, ""), hdr)
			if err != nil {
				errs <- err.Error()
				return
			}
			if err := res.Body.Close(); err != nil {
				errs <- err.Error()
			}
			if res.StatusCode != http.StatusOK {
				errs <- fmt.Sprintf("request %d: status %d", i, res.StatusCode)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	w.finish()
	m := w.m.snapshot()
	if len(m.calls) != n {
		t.Fatalf("Reserve was given %d calls, want %d", len(m.calls), n)
	}
	for _, c := range m.calls {
		var i int
		if _, err := fmt.Sscanf(c.Session, "sess-%d", &i); err != nil {
			t.Fatalf("a call's session is %q", c.Session)
		}
		want := map[string]string{"team": "red"}
		if p := projects[i%len(projects)]; p != "" {
			want[contract.TagProject] = p
		}
		if got := c.Caller.Tags; len(got) != len(want) || got["team"] != want["team"] || got[contract.TagProject] != want[contract.TagProject] {
			t.Errorf("request %d: the caller's tags are %v, want %v", i, got, want)
		}
	}
}

func TestSessionOfTheCall(t *testing.T) {
	const (
		first = `{"role":"user","content":"回答一个字：好"}`
		hello = `{"role":"user","content":"hello"}`
	)
	long := strings.Repeat("s", 256)
	body := func(messages ...string) string {
		return `{"model":"` + model + `","messages":[` + strings.Join(messages, ",") + `],"max_tokens":1024}`
	}
	for _, tc := range []struct {
		name string
		body string
		hdr  map[string]string
		want string
	}{
		{"the first user message", body(first), nil, "godwit-cd7a17c4a05657d89e1da9fc"},
		{
			"a later turn of the same conversation", body(first, `{"role":"assistant","content":"好"}`, `{"role":"user","content":"再来一个"}`),
			nil, "godwit-cd7a17c4a05657d89e1da9fc",
		},
		{
			"a system message before the first user message", body(`{"role":"system","content":"be brief"}`, first),
			nil, "godwit-cd7a17c4a05657d89e1da9fc",
		},
		{"another conversation", body(hello), nil, "godwit-b5344ebd07750817371cf467"},
		{"the agent's own session header", body(first), map[string]string{"x-session-id": "sess-from-agent"}, "sess-from-agent"},
		{"a session header of 256 bytes is taken whole", body(first), map[string]string{"x-session-id": long}, long},
		{"a session header of 257 bytes is passed over", body(first), map[string]string{"x-session-id": long + "s"}, "godwit-cd7a17c4a05657d89e1da9fc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := okUpstream(t)
			w := worldOn(t, u, options{})
			hdr := map[string]string{"Authorization": "Bearer " + callerKey}
			for k, v := range tc.hdr {
				hdr[k] = v
			}
			if r := w.callHeaders(tc.body, hdr); r.status != http.StatusOK {
				t.Fatalf("status %d, want 200; body %s", r.status, r.body)
			}
			w.finish()
			m := w.m.snapshot()
			if len(m.calls) != 1 || m.calls[0].Session != tc.want {
				got := ""
				if len(m.calls) == 1 {
					got = m.calls[0].Session
				}
				t.Fatalf("the call's session is %q, want %q", got, tc.want)
			}
		})
	}
}
