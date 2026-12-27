package chat_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQuotedAPIKeyIsMaskedInLocalUpstreamErrorRecord(t *testing.T) {
	for _, value := range []string{"synthetic remaining-material", "synthetic,remaining-material", "synthetic;remaining-material", "synthetic}remaining-material", "synthetic\"remaining-material"} {
		t.Run(value, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"error": map[string]string{"message": "bad synthetic input", "type": "invalid_request_error", "api_key": value}})
			if err != nil {
				t.Fatal(err)
			}
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, string(body))
			})
			world := worldOn(t, u, options{})
			response := world.call(request(false, ""))
			if response.status != http.StatusBadRequest {
				t.Fatalf("status %d", response.status)
			}
			ends := 0
			for _, rec := range world.records() {
				if rec.Kind != contract.RecordCallEnd {
					continue
				}
				ends++
				if len(rec.Call.Attempts) != 1 {
					t.Fatalf("attempts %+v", rec.Call.Attempts)
				}
				text := rec.Call.Attempts[0].Error
				if strings.Contains(text, value) || strings.Contains(text, "remaining-material") || !strings.Contains(text, `"api_key":"[redacted]"`) {
					t.Fatalf("upstream value reached observer: %q", text)
				}
			}
			if ends != 1 {
				t.Fatalf("call end count %d", ends)
			}
		})
	}
}
