package systemone_test

import (
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestProjectRequiredHTTP(t *testing.T) {
	cfg := `{"no_project":"reject","keys":[{"id":"lab-a","key":"` + callerKey + `","projects":["eval"]}]}`
	u := replying(t, 200, okReply(t))
	w := worldOnWith(t, u, options{authCfg: cfg})
	r := w.call(okRequest(t))
	const want = `{"detail":{"error_type":"invalid_request_error","code":"project_required","message":"this key must name a project in X-Godwit-Project"}}`
	if r.status != 400 || string(r.body) != want {
		t.Fatalf("status %d, body %s; want 400 and %s", r.status, r.body, want)
	}
	if got := r.header.Get("X-Godwit-Outcome"); got != "refused" {
		t.Fatalf("X-Godwit-Outcome %q, want refused", got)
	}
	ok := w.send(req{body: okRequest(t), key: callerKey, header: map[string]string{"X-Godwit-Project": "eval"}})
	if ok.status != 200 || ok.header.Get("X-Godwit-Project") != "eval" {
		t.Fatalf("with a project: status %d, header %v, body %s", ok.status, ok.header, ok.body)
	}
}

func TestModelNotAllowedHTTP(t *testing.T) {
	cfg := `{"keys":[{"id":"lab-a","key":"` + callerKey + `","projects":["eval"]}]}`
	u := replying(t, 200, okReply(t))
	w := worldOnWith(t, u, options{authCfg: cfg, eng: engine.Options{Projects: map[string]engine.Project{"eval": {Models: []string{"other"}}}}})
	r := w.send(req{body: okRequest(t), key: callerKey, header: map[string]string{"X-Godwit-Project": "eval"}})
	const want = `{"detail":{"error_type":"api_error","code":"model_not_allowed","message":"model \"jev-latest\" is not allowed for project \"eval\""}}`
	if r.status != 403 || string(r.body) != want || r.header.Get("X-Godwit-Outcome") != "refused" {
		t.Fatalf("status %d, header %v, body %s; want 403 and %s", r.status, r.header, r.body, want)
	}
}
