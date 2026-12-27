package openaichat

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestGatewayErrorReasons(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, tc := range []struct {
		kind          contract.OutcomeKind
		reason        contract.ExhaustedReason
		code, message string
	}{
		{contract.OutcomeExhausted, contract.ReasonNoSources, "no_sources", "no account can serve this model now"},
		{contract.OutcomeExhausted, contract.ReasonRetryExhausted, "retry_exhausted", "retry budget exhausted"},
		{contract.OutcomeStalled, "", "stalled", "call stalled without progress"},
		{contract.OutcomeDeadline, "", "deadline_exceeded", "call deadline exceeded"},
		{contract.OutcomeResultInvalid, "", "result_invalid", "upstream result is invalid"},
		{contract.OutcomeInternal, "", "internal_error", "internal error"},
	} {
		for _, explicit := range []bool{false, true} {
			t.Run(tc.code+map[bool]string{false: "/default", true: "/explicit"}[explicit], func(t *testing.T) {
				o := contract.Outcome{Kind: tc.kind, Reason: tc.reason, Code: "upstream_code", Type: "custom_type"}
				message := tc.message
				if explicit {
					o.Message = "provided message"
					message = o.Message
				}
				w := httptest.NewRecorder()
				if err := in.WriteOutcome(t.Context(), w, o); err != nil {
					t.Fatal(err)
				}
				var value struct {
					Error struct{ Code, Message, Type string }
				}
				if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
					t.Fatal(err)
				}
				if value.Error.Code != tc.code || value.Error.Message != message || value.Error.Type != "custom_type" {
					t.Fatalf("body %s", w.Body.String())
				}

				stream := httptest.NewRecorder()
				writer := openStream(t, in, stream, callFor(false))
				defer writer.Close()
				if err := writer.Fail(t.Context(), o); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(stream.Body.String(), `"code":"`+tc.code+`"`) || !strings.Contains(stream.Body.String(), `"message":"`+message+`"`) || strings.Contains(stream.Body.String(), "[DONE]") {
					t.Fatal(stream.Body.String())
				}
			})
		}
	}
}
