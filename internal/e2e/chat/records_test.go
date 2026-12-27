package chat_test

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallEndFromLocalChatUpstream(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("X-Request-Id", "local-request")
		jsonReply(w, http.StatusOK, string(sample))
	})
	w := worldOn(t, u, options{})
	response := w.call(request(false, ""))
	if response.status != 200 {
		t.Fatalf("status %d", response.status)
	}
	var ends []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordCallEnd {
			ends = append(ends, rec)
		}
	}
	if len(ends) != 1 {
		t.Fatalf("ends=%d", len(ends))
	}
	rec := ends[0]
	if rec.CallID != response.header.Get("X-Godwit-Call-Id") || rec.Call.CallKind != "chat" || rec.Call.Ingress != "openai-chat" || rec.Call.Model != model || rec.Call.Stop != contract.CallStopAnswered || len(rec.Call.Attempts) != 1 || rec.Call.Attempts[0].RequestID != "local-request" || rec.Usage["input_tokens"].Value == 0 {
		t.Fatalf("record %+v call %+v", rec, rec.Call)
	}
}

func TestDeniedProjectCallEnd(t *testing.T) {
	w := newWorld(t, options{authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["allowed"]}]}`})
	response := w.callHeaders(request(false, ""), map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "denied"})
	if response.status != 403 {
		t.Fatalf("status %d", response.status)
	}
	var ends []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordCallEnd {
			ends = append(ends, rec)
		}
	}
	if len(ends) != 1 || ends[0].Call.Project != "" || ends[0].Call.DeclaredProject != "denied" || ends[0].Call.KeyID != "test-identity" || ends[0].Call.Code != "project_not_allowed" || ends[0].Seq != 0 {
		t.Fatalf("records %+v", ends)
	}
}
