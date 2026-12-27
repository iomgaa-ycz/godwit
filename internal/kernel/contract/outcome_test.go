package contract_test

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestOutcomeStatusCodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		o    contract.Outcome
		want int
	}{
		{"success", contract.Outcome{Kind: contract.OutcomeSuccess}, 200},
		{"request rejected copies the upstream", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 413, Message: "too large"}, 413},
		{"refused by auth", (&contract.Reject{Status: 401, Message: "unknown key"}).Outcome(), 401},
		{"refused by the meter", (&contract.Reject{Status: 402, Message: "no balance"}).Outcome(), 402},
		{"refused, bad header", (&contract.Reject{Status: 400, Message: "bad deadline"}).Outcome(), 400},

		{"refused, no status", contract.Outcome{Kind: contract.OutcomeRefused}, 403},
		{"refused with 200", contract.Outcome{Kind: contract.OutcomeRefused, Status: 200}, 403},
		{"refused with 302", contract.Outcome{Kind: contract.OutcomeRefused, Status: 302}, 403},
		{"refused with 600", contract.Outcome{Kind: contract.OutcomeRefused, Status: 600}, 403},
		{"refused with 451", contract.Outcome{Kind: contract.OutcomeRefused, Status: 451}, 451},
		{"request rejected, no status", contract.Outcome{Kind: contract.OutcomeRequestRejected}, 400},
		{"result invalid", contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "not json"}, 422},
		{"exhausted", contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}, 503},
		{"deadline", contract.Outcome{Kind: contract.OutcomeDeadline}, 504},
		{"stalled", contract.Outcome{Kind: contract.OutcomeStalled}, 503},
		{"internal", contract.Outcome{Kind: contract.OutcomeInternal}, 500},

		{"canceled", contract.Outcome{Kind: contract.OutcomeCanceled}, 499},
	} {
		if got := tc.o.StatusCode(); got != tc.want {
			t.Errorf("%s: StatusCode() = %d, want %d", tc.name, got, tc.want)
		}
	}
	refused := (&contract.Reject{Status: 401, Message: "unknown key"}).Outcome()
	if refused.Kind != contract.OutcomeRefused || refused.Message != "unknown key" {
		t.Errorf("Reject.Outcome() = %+v", refused)
	}
}

func exhaustedAfter(reason contract.ExhaustedReason, now time.Time, coolingUntil []time.Time) contract.Outcome {
	o := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: reason}
	for _, u := range coolingUntil {
		if d := u.Sub(now); d > 0 && (o.RetryAfter == 0 || d < o.RetryAfter) {
			o.RetryAfter = d
		}
	}
	return o
}

func TestExhaustedRetryAfter(t *testing.T) {
	t.Parallel()
	with := exhaustedAfter(contract.ReasonNoSources, at, []time.Time{at.Add(90 * time.Second), at.Add(30 * time.Second)})
	if with.StatusCode() != 503 || with.RetryAfter != 30*time.Second {
		t.Errorf("with a cooling account: %+v", with)
	}
	without := exhaustedAfter(contract.ReasonRetryExhausted, at, nil)
	if without.StatusCode() != 503 || without.RetryAfter != 0 {
		t.Errorf("with no cooling account: %+v", without)
	}
}

func TestExhaustedAfterSkipAdapterStillRetryAfter(t *testing.T) {
	t.Parallel()
	last := &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true}
	if err := last.Validate(); err != nil {
		t.Fatal(err)
	}
	earlier := &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: at.Add(2 * time.Minute)},
	}
	if err := earlier.Validate(); err != nil {
		t.Fatal(err)
	}
	var cooling []time.Time
	for _, f := range []*contract.Failure{earlier, last} {
		if f.Cooldown != nil {
			cooling = append(cooling, f.Cooldown.Until)
		}
	}
	o := exhaustedAfter(contract.ReasonNoSources, at, cooling)
	if o.Reason != contract.ReasonNoSources || o.StatusCode() != 503 || o.RetryAfter != 2*time.Minute {
		t.Errorf("outcome = %+v, want no_sources, 503, Retry-After 2m", o)
	}
}

func TestRejectOutcomeCarriesTypeAndCode(t *testing.T) {
	t.Parallel()
	o := (&contract.Reject{
		Status: 402, Message: "no balance", Type: "budget_exceeded", Code: "insufficient_balance",
	}).Outcome()
	if o.Kind != contract.OutcomeRefused || o.Status != 402 || o.Message != "no balance" {
		t.Errorf("Reject.Outcome() = %+v, want a refusal with 402 and the message", o)
	}
	if o.Type != "budget_exceeded" || o.Code != "insufficient_balance" {
		t.Errorf("Type, Code = %q, %q; want budget_exceeded, insufficient_balance", o.Type, o.Code)
	}
	if o.Raw != nil || o.Protocol != "" || o.Param != "" {
		t.Errorf("a refusal set the fields that come from an upstream: %+v", o)
	}
	if o.StatusCode() != 402 {
		t.Errorf("StatusCode() = %d, want 402", o.StatusCode())
	}

	none := (&contract.Reject{Status: 401, Message: "unknown key"}).Outcome()
	if none.Type != "" || none.Code != "" {
		t.Errorf("Type, Code = %q, %q; want both empty", none.Type, none.Code)
	}
}
