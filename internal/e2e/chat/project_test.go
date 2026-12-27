package chat_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const projectRequiredBody = `{"error":{"code":"project_required","message":"this key must name a project in X-Godwit-Project","type":"invalid_request_error"}}`

func TestProjectRequiredEndToEnd(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ []byte) {
		rw.Header().Set("X-Godwit-Project", "forged")
		jsonReply(rw, http.StatusOK, string(sample))
	})
	w := worldOn(t, u, options{authCfg: `{"no_project":"reject","keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`})
	with := func(extra map[string]string) reply {
		h := map[string]string{"Authorization": "Bearer fake-test-caller"}
		for k, v := range extra {
			h[k] = v
		}
		return w.callHeaders(request(false, ""), h)
	}

	refused := with(nil)
	if refused.status != http.StatusBadRequest || strings.TrimSpace(string(refused.body)) != projectRequiredBody {
		t.Fatalf("status %d body %s", refused.status, refused.body)
	}
	if refused.header.Get("X-Godwit-Call-Id") == "" || refused.header.Get("X-Godwit-Outcome") != "refused" || len(refused.header.Values("X-Godwit-Policy")) != 0 || len(refused.header.Values("X-Godwit-Project")) != 0 {
		t.Fatalf("headers %v", refused.header)
	}

	named := with(map[string]string{contract.HeaderProject: "eval"})
	if named.status != http.StatusOK || !slices.Equal(named.header.Values("X-Godwit-Project"), []string{"eval"}) {
		t.Fatalf("a call that names its project: status %d, header %v", named.status, named.header.Values("X-Godwit-Project"))
	}
	empty := with(map[string]string{contract.HeaderProject: ""})
	if empty.status != http.StatusBadRequest || !strings.Contains(string(empty.body), "X-Godwit-Project is empty") || strings.Contains(string(empty.body), "project_required") {
		t.Fatalf("an empty header: status %d body %s", empty.status, empty.body)
	}
	timed := with(map[string]string{contract.HeaderDeadline: "30"})
	if timed.status != http.StatusBadRequest || !strings.Contains(string(timed.body), "project_required") {
		t.Fatalf("status %d body %s", timed.status, timed.body)
	}

	ends := callEnds(w)
	if len(ends) != 4 {
		t.Fatalf("%d call records, want 4", len(ends))
	}
	first := ends[0]
	call := first.Call
	if first.Outcome != contract.OutcomeRefused || first.Status != http.StatusBadRequest || call.Stop != contract.CallStopRefused || call.Code != "project_required" || call.KeyID != "test-identity" {
		t.Fatalf("record %s %d stop %q code %q key %q", first.Outcome, first.Status, call.Stop, call.Code, call.KeyID)
	}
	if call.DeclaredProject != "" || call.Project != "" || call.Policy != "" || call.PolicySource != "" || call.Model != "" || len(call.Attempts) != 0 {
		t.Fatalf("the refusal recorded %+v", call)
	}
	if last := ends[3].Call; last.Deadline != 30*time.Second || last.DeadlineSource != contract.DeadlineFromHeader || last.Code != "project_required" {
		t.Fatalf("deadline %v from %q code %q", last.Deadline, last.DeadlineSource, last.Code)
	}
	if u.count() != 1 {
		t.Fatalf("%d upstream requests, want 1", u.count())
	}
}

func TestModelNotAllowedEndToEnd(t *testing.T) {
	u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(rw, http.StatusOK, string(readSample(t, "glm_nonstream.json")))
	})
	w := worldOn(t, u, options{
		authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`,
		eng:     engine.Options{Projects: map[string]engine.Project{"eval": {Models: []string{"other"}}}},
	})
	r := w.callHeaders(request(true, ""), map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "eval"})
	const want = `{"error":{"code":"model_not_allowed","message":"model \"` + model + `\" is not allowed for project \"eval\"","type":"permission_error"}}`
	if r.status != http.StatusForbidden || strings.TrimSpace(string(r.body)) != want {
		t.Fatalf("status %d body %s", r.status, r.body)
	}
	if r.header.Get("X-Godwit-Outcome") != "refused" || !slices.Equal(r.header.Values("X-Godwit-Project"), []string{"eval"}) || u.count() != 0 {
		t.Fatalf("headers %v, %d upstream requests", r.header, u.count())
	}
}
