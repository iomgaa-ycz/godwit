package chat_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestRequestLimitDoesNotRotateOrCool(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			const message = "max_tokens 超过上限"
			first := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, `{"error":{"message":"`+message+`"}}`)
			})
			second := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, body400)
			})
			a1 := account1("a1", first.base(), upKey)
			a2 := account1("a2", second.base(), upKey)
			a1.Priority, a2.Priority = 1, 0

			w := newWorld(t, options{accounts: []account.Account{a2, a1}})
			r := w.call(request(stream, ""))
			if r.status != http.StatusBadRequest {
				t.Errorf("status %d, want 400; body %s", r.status, r.body)
			}
			if got := gjson.GetBytes(r.body, "error.message").String(); got != message {
				t.Errorf("error.message %q, want %q", got, message)
			}
			if got := first.count(); got != 1 {
				t.Errorf("first upstream received %d requests, want 1", got)
			}
			if got := second.count(); got != 0 {
				t.Errorf("second upstream received %d requests, want 0", got)
			}
			now := time.Now()
			if state := w.acct.Snapshot(now); len(state.Cooldowns) != 0 {
				t.Errorf("cooldown records %+v, want none", state.Cooldowns)
			}
			candidates, back := w.acct.Candidates(model, now, nil, nil)
			if !slices.ContainsFunc(candidates, func(c account.Candidate) bool { return c.Account.ID == a1.ID }) || !back.IsZero() {
				t.Errorf("first account not immediately eligible: candidates %+v, back %v", candidates, back)
			}
			w.wantFailures(contract.OutcomeRequestRejected)
		})
	}
}
