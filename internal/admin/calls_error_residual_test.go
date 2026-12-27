package admin

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const residualCredential = "fake-residual-credential-0123456789"

func detailError(t *testing.T, raw string) string {
	t.Helper()
	s := recoveredSummary()
	forms := redact.Forms([]contract.Credential{contract.NewCredential([]byte(residualCredential))}, nil, true)
	s.Record.Call.Attempts[0].Error = redact.ErrorText(raw, forms, 500)
	r := newCallsRig(t, callsNow)
	r.ledger = callsLedger([]ledgerapi.Summary{s})
	code, body := r.get("/admin/v1/calls/17")
	if code != 200 {
		t.Fatalf("detail status %d %v", code, body)
	}
	records := listAt(t, body["attempt_records"])
	text, _ := objectAt(t, records[0])["error"].(string)
	return text
}

func TestCallsDetailErrorMasksTheWholeCredentialAndBracketedAddresses(t *testing.T) {
	for _, raw := range []string{
		"rejected key " + residualCredential + " by upstream",
		"dial tcp [2001:db8::7]:443 refused",
	} {
		got := detailError(t, raw)
		if strings.Contains(got, residualCredential) || strings.Contains(got, "2001:db8") || !strings.Contains(got, "redacted") {
			t.Fatalf("not masked: %q", got)
		}
	}
}

func TestCallsDetailErrorKnownResidualPartialEchoIsNotMasked(t *testing.T) {
	fragment := residualCredential[:12]
	got := detailError(t, "upstream echoed "+fragment+" back")
	if !strings.Contains(got, fragment) {
		t.Fatalf("known residual changed (partial echo is no longer left as is): %q", got)
	}
}

func TestCallsDetailErrorKnownResidualBase64FormIsNotMasked(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(residualCredential))
	got := detailError(t, "authorization "+encoded+" invalid")
	if !strings.Contains(got, encoded) {
		t.Fatalf("known residual changed (the Base64 form is no longer left as is): %q", got)
	}
}

func TestCallsDetailErrorKnownResidualUnbracketedIPv6IsNotMasked(t *testing.T) {
	got := detailError(t, "dial tcp 2001:db8::7 refused")
	if !strings.Contains(got, "2001:db8::7") {
		t.Fatalf("known residual changed (an unbracketed IPv6 address is no longer left as is): %q", got)
	}
}
