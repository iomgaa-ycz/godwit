package systemone_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/policy/experiment"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
)

func TestBudgetRefusalHTTP(t *testing.T) {
	const message = `budget "rule-e2e" refused the call`
	type refusal struct {
		status             int
		code               string
		wait               time.Duration
		retryAfter, advice string
	}
	exceeded := refusal{429, budgetsapi.ReasonBudgetExceeded, 90*time.Second + time.Millisecond, "91", "false"}
	total := exceeded
	total.wait, total.retryAfter = 0, ""
	for _, mode := range []string{"", online.ID, experiment.ID} {
		for name, c := range map[string]refusal{
			"exceeded": exceeded, "exceeded without an end": total,
			"unpriced": {403, budgetsapi.ReasonModelUnpriced, 0, "", ""}, "unwritable": {503, budgetsapi.ReasonBudgetLogUnwritable, 0, "", ""},
		} {
			t.Run(cmp.Or(mode, contract.StandardPolicy)+"/"+name, func(t *testing.T) {
				u := replying(t, 200, okReply(t))
				w := worldOnWith(t, u, options{enabled: []string{online.ID, experiment.ID}, refuse: func(context.Context) error {
					return &contract.Reject{
						Status: c.status, Message: message, Code: c.code,
						Err: &budgetsapi.Refusal{RuleID: "rule-e2e", Reason: c.code, Wait: c.wait},
					}
				}})
				q := req{body: okRequest(t), key: callerKey, header: map[string]string{}}
				if mode != "" {
					q.header[contract.HeaderPolicy] = mode
				}
				want := fmt.Sprintf(`{"detail":{"error_type":"api_error","code":%q,"message":%q}}`, c.code, message)
				streaming := q
				streaming.body = bytes.Replace(q.body, []byte("{"), []byte(`{"stream":true,`), 1)
				for _, q := range []req{q, streaming} {
					r := w.send(q)
					if r.status != c.status || string(r.body) != want {
						t.Fatalf("status %d body %s, want %d %s", r.status, r.body, c.status, want)
					}
					if h := r.header; h.Get("Retry-After") != c.retryAfter || h.Get("X-Should-Retry") != c.advice || h.Get("X-Godwit-Outcome") != "refused" {
						t.Fatalf("headers %v", h)
					}
				}
				w.wantFailures(contract.OutcomeRefused, contract.OutcomeRefused)
				if j := w.m.snapshot().journal; !slices.Equal(j, []string{"Reserve", "Reserve"}) || u.count() != 0 {
					t.Fatalf("meter journal %v, %d upstream requests", j, u.count())
				}
			})
		}
	}
}
