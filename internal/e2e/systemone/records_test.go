package systemone_test

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallEndFromLocalUpstream(t *testing.T) {
	u := replying(t, http.StatusOK, okReply(t))
	w := worldOn(t, u)
	response := w.call(okRequest(t))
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
	if rec.CallID != response.header.Get("X-Godwit-Call-Id") || rec.Call.CallKind != "systemone" || rec.Call.Model != model || rec.Call.Stop != contract.CallStopAnswered || len(rec.Call.Attempts) != 1 || rec.Call.Attempts[0].End != contract.AttemptSuccess {
		t.Fatalf("record %+v call %+v", rec, rec.Call)
	}
}
