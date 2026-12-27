package chat_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
)

func TestFallbackSendsAliasAndKeepsReply(t *testing.T) {
	for _, missingPrimary := range []bool{false, true} {
		name := "primary fails"
		if missingPrimary {
			name = "primary absent"
		}
		t.Run(name, func(t *testing.T) {
			primary := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusServiceUnavailable, `{"error":{"message":"unavailable"}}`)
			})
			const fallback = "fallback"
			sample := strings.Replace(string(readSample(t, "glm_nonstream.json")), `"model":"`+model+`"`, `"model":"`+aliased+`"`, 1)
			backup := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { jsonReply(w, http.StatusOK, sample) })
			a1 := account1("a1", primary.base(), upKey)
			a2 := account1("a2", primary.base(), upKey)
			b1 := account1("b1", backup.base(), upKey)
			b1.Models = []string{fallback}
			b1.UpstreamNames = map[string]string{fallback: aliased}
			accounts := []account.Account{a1, a2, b1}
			if missingPrimary {
				accounts = []account.Account{b1}
			}
			w := worldOn(t, primary, options{accounts: accounts, enabled: []string{online.ID}, eng: engine.Options{Models: map[string]engine.ModelPolicy{model: {Policy: "online", Fallback: []string{fallback}}}}})
			r := w.call(request(false, ""))
			if r.status != http.StatusOK || string(r.body) != sample {
				t.Fatalf("status %d, body %q", r.status, r.body)
			}
			want := 2
			if missingPrimary {
				want = 0
			}
			if r.header.Get("X-Godwit-Policy") != "online" || r.header.Get("X-Godwit-Model") != fallback || r.header.Get("X-Godwit-Upstream-Model") != aliased {
				t.Fatal("fallback identity", r.header)
			}
			if primary.count() != want {
				t.Fatalf("primary calls %d, want %d", primary.count(), want)
			}
			if got := sentModel(t, backup); got != aliased {
				t.Fatalf("fallback request model %q, want %q", got, aliased)
			}
		})
	}
}
