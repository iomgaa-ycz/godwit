package account

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCandidatesExcludePairsBeforeRecovery(t *testing.T) {
	tb := newTable(t, acct("a", "m", "f"), acct("b", "m"))
	failure := &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: t0.Add(time.Minute)}}
	if err := tb.Fail("a", 1, "m", failure, false, t0); err != nil {
		t.Fatal(err)
	}
	excluded := map[CandidateKey]struct{}{ExcludedKey("a", "m"): {}}
	cands, back := tb.Candidates("m", t0, excluded, nil)
	if len(cands) != 1 || cands[0].Account.ID != "b" || !back.IsZero() {
		t.Fatal("excluded cooldown influenced selection")
	}
	cands, back = tb.Candidates("f", t0, excluded, nil)
	if len(cands) != 1 || cands[0].Account.ID != "a" || !back.IsZero() {
		t.Fatal("excluding a pair removed another model")
	}
	cands, back = tb.Candidates("m", t0, nil, nil)
	if len(cands) != 1 || !back.Equal(t0.Add(time.Minute)) {
		t.Fatal("unexcluded cooldown lost recovery time")
	}
}
