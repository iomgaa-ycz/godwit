package pluginrt

import (
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestPolicyRepublishRejectsWholeTransaction(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		name := "returned error"
		if ignore {
			name = "ignored error"
		}
		t.Run(name, func(t *testing.T) {
			var rep contract.Republisher
			dynamic := livePlugin("dynamic", &rep, nil, nil)
			dynamic.Slots = []string{"strategy", "policy"}
			apply := dynamic.Apply
			dynamic.Apply = func(c contract.Ctx) error {
				if _, err := c.Registry().Policy("old", emptyPolicy{}); err != nil {
					return wrap(err)
				}
				return apply(c)
			}
			rt, logs := newRTLog(t, dynamic)
			defer stopRT(t, rt)
			reconcile(t, rt, ent("dynamic", "{}"))

			if err := rep.Republish(only("previous")); err != nil {
				t.Fatal(err)
			}
			before, release := rt.Acquire()
			defer release()
			var registrationErr error
			err := rep.Republish(func(r contract.Registry) error {
				if _, err := r.Strategy("partial", &fakeStrat{tag: "partial"}); err != nil {
					return wrap(err)
				}
				_, registrationErr = r.Policy("late", emptyPolicy{})
				if ignore {
					return nil
				}
				return wrap(registrationErr)
			})
			if registrationErr == nil || err == nil {
				t.Errorf("registration error=%v, transaction error=%v; both must fail", registrationErr, err)
			}
			after, done := rt.Acquire()
			defer done()
			if after != before || after.Gen() != before.Gen() {
				t.Error("failed transaction changed set or generation")
			}
			if _, ok := after.Policy("old"); !ok {
				t.Error("old policy lost")
			}
			if _, ok := after.Policy("late"); ok {
				t.Error("rejected policy published")
			}
			if _, ok := after.Strategy("partial"); ok {
				t.Error("partial transaction published")
			}
			if _, ok := after.Strategy("previous"); !ok {
				t.Error("previous dynamic bundle lost")
			}
			if n := runtimeCount(rt, "dynamic", "policy_republish_rejected"); n != 1 {
				t.Errorf("rejection count=%d", n)
			}
			text := logs.String()
			if n := strings.Count(text, `"reason":"policy_requires_configuration_validation"`); n != 1 || !strings.Contains(text, `"level":"WARN"`) || !strings.Contains(text, `"plugin":"dynamic"`) {
				t.Errorf("expected one warning with plugin and reason: %s", text)
			}

			if err := rep.Republish(only("next")); err != nil {
				t.Fatal(err)
			}
			next, nextDone := rt.Acquire()
			defer nextDone()
			if next.Gen() != before.Gen()+1 {
				t.Error("other-slot update did not publish exactly once")
			}
			if _, ok := next.Strategy("next"); !ok {
				t.Error("other-slot update missing")
			}
			if _, ok := next.Policy("old"); !ok {
				t.Error("other-slot update lost old policy")
			}
		})
	}
}
