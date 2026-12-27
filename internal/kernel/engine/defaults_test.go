package engine

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestKindDefaultsAreChecked(t *testing.T) {
	const logged = "plugin failed: internal error"
	for _, tc := range []struct {
		name string
		mod  func(k *fakeKind)
		want string
	}{
		{"negative retries", func(k *fakeKind) { k.retries = -1 }, "negative default retries -1"},
		{"negative backoff base", func(k *fakeKind) { k.backoffBase = -time.Second }, "negative default backoff base -1s"},
		{"negative backoff max", func(k *fakeKind) { k.backoffMax = -time.Second }, "negative default backoff max -1s"},
		{"negative round wait max", func(k *fakeKind) { k.roundWaitMax = -time.Second }, "negative default round wait max -1s"},
		{"negative deadline", func(k *fakeKind) { k.deadline = -time.Second }, "negative default deadline -1s"},
		{"backoff base above max", func(k *fakeKind) { k.backoffBase, k.backoffMax = 3*time.Second, 2*time.Second }, "backoff base 3s is above the backoff max 2s"},
		{"retries with no backoff base", func(k *fakeKind) { k.retries, k.backoffBase = 1, 0 }, "1 retries and a backoff base of zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) { tc.mod(f.kind) })
				defer f.stop()
				if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
					t.Fatalf("status %d, want 500", rec.Code)
				}
				if n := f.count(hook.SlotKind, "kind", hook.EventInternal); n != 1 {
					t.Fatalf("counted %d internal errors under the kind, want 1", n)
				}
				logs := f.logs.String()
				if n := strings.Count(logs, logged); n != 1 || !strings.Contains(logs, tc.want) {
					t.Fatalf("%d log lines %q, want 1 that says %q:\n%s", n, logged, tc.want, logs)
				}
				if f.j.count("auth.Authenticate") != 0 || f.j.count("up.Send") != 0 {
					t.Fatalf("the call went on: %v", f.j.all())
				}
				f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
			})
		})
	}

	t.Run("negative deadline with the caller's own deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) { f.kind.deadline = -time.Second })
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "5")
			if rec := f.serveReq(r); rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500", rec.Code)
			}
		})
	})

	for name, mod := range map[string]func(k *fakeKind){
		"all zero":       func(k *fakeKind) { k.retries, k.backoffBase, k.backoffMax, k.roundWaitMax = 0, 0, 0, 0 },
		"flat backoff":   func(k *fakeKind) { k.backoffBase, k.backoffMax = time.Second, time.Second },
		"never wait":     func(k *fakeKind) { k.roundWaitMax = 0 },
		"the fake's own": func(*fakeKind) {},
	} {
		t.Run("valid: "+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) { mod(f.kind) })
				defer f.stop()
				if rec := f.serve(false); rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", rec.Code)
				}
			})
		})
	}
}

func TestKindDefaultsAreReadOnceForACall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, reask)
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "5")
		if rec := f.serveReq(r); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if f.j.count("up.Send") != 2 || f.j.count("kind.Defaults") != 1 {
			t.Fatalf("%d sends and %d reads of the defaults, want 2 and 1: %v", f.j.count("up.Send"), f.j.count("kind.Defaults"), f.j.all())
		}
	})
}

func TestWatchdogDefaultsAreChecked(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first, gap time.Duration
		want       string
	}{
		{"negative first", -time.Second, 0, "first event timeout"},
		{"negative gap", 0, -time.Second, "event gap timeout"},
		{"zero disables both", 0, 0, ""},
		{"positive", time.Minute, time.Second, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDefaults(contract.GovernanceDefaults{FirstEventTimeout: tc.first, EventGapTimeout: tc.gap})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPoliciesAcceptZeroWatchdogDefaults(t *testing.T) {
	for _, name := range []string{"experiment", "online"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				table := experimentTable()
				if name == "online" {
					table = executionOnline()
				}
				f := newFx(t, withPolicy(name, table), withModels(map[string]ModelPolicy{"m": {Policy: name}}))
				defer f.stop()
				if rec := f.serve(false); rec.Code != http.StatusOK {
					t.Fatalf("status = %d", rec.Code)
				}
			})
		})
	}
}
