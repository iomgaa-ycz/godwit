package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type resetWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *resetWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestResetWaiterCancellationKeepsHolderLocked(t *testing.T) {
	for _, point := range []string{"week", "expiry initial", "expiry recheck"} {
		for _, stopped := range []string{"before wait", "during wait", "deadline"} {

			if point == "expiry recheck" && stopped != "before wait" {
				continue
			}
			t.Run(point+"/"+stopped, func(t *testing.T) {
				f := newResetFixture(t)
				cause := contract.RestoreNoCandidate
				if point != "week" {
					cause = contract.RestoreScheduled
				}

				if point == "expiry recheck" {
					base := f.a.resetClient.Transport
					f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
						res, err := base.RoundTrip(r)
						if strings.HasSuffix(r.URL.Path, "/rate-limit-reset-credits") {
							f.state.mu.Lock()
						}
						if err != nil {
							return res, fmt.Errorf("test initial expiry inspection: %w", err)
						}
						return res, nil
					})
				} else {
					f.state.mu.Lock()
				}
				defer f.state.mu.Unlock()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := context.Canceled
				switch stopped {
				case "deadline":
					var stop context.CancelFunc
					ctx, stop = context.WithDeadline(t.Context(), time.Unix(1, 0))
					defer stop()
					want = context.DeadlineExceeded
				case "before wait":
					cancel()
				}

				wait := &resetWaitContext{Context: ctx, waiting: make(chan struct{})}
				if point == "expiry recheck" {
					ctx, cancel = context.WithCancel(t.Context())
					defer cancel()
					wait.Context = ctx
					want = context.Canceled

					base := f.a.resetClient.Transport
					f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
						res, err := base.RoundTrip(r)
						if strings.HasSuffix(r.URL.Path, "/rate-limit-reset-credits") {
							cancel()
						}
						if err != nil {
							return res, fmt.Errorf("test canceled expiry inspection: %w", err)
						}
						return res, nil
					})
				}
				done := make(chan error, 1)
				go func() {
					out, err := f.a.RestoreQuota(wait, f.acct, cause)
					if out.Restored {
						t.Error("canceled waiter reported restored")
					}
					done <- err
				}()
				if stopped == "during wait" && point != "expiry recheck" {
					select {
					case <-wait.waiting:
						cancel()
					case <-time.After(time.Second):
						t.Fatal("inquiry did not enter a cancellable wait")
					}
				}
				select {
				case err := <-done:
					if !errors.Is(err, want) {
						t.Fatalf("want %v, got %v", want, err)
					}
				case <-time.After(time.Second):
					t.Fatal("canceled inquiry remained blocked while holder kept lock")
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				wantReads, wantLists := 0, 0
				if point == "expiry recheck" {
					wantReads, wantLists = 1, 1
				}
				if f.reads != wantReads || f.lists != wantLists || f.consumes != 0 {
					t.Fatal("waiter performed requests after cancellation", f.reads, f.lists, f.consumes)
				}
			})
		}
	}
}

func TestResetExpiringSuccessSurvivesInvalidCountAndRereadFailure(t *testing.T) {
	f := newResetFixture(t)
	f.answer = `{"code":"reset","windows_reset":-1}`
	f.usageAt = func(n int) (int, string) {
		if n > 2 {
			return 502, `access-marker`
		}
		return 200, f.usage
	}
	out := f.restore(t, contract.RestoreScheduled)
	if !out.Restored || out.Quota != nil || f.consumes != 1 || len(f.state.spent) != 0 {
		t.Fatal("confirmed expiring reset lost or wrote a weekly record", out, f.consumes)
	}
	if len(f.state.uses) != 1 || f.state.uses[0].Reason != "expiring" || f.state.uses[0].Windows != 0 {
		t.Fatal("expiring reset missing from valid history")
	}
	if !f.state.expiryNext[f.acct.ID].Equal(f.clock.now().Add(5*time.Minute)) || f.state.rereadFailures.Load() != 1 {
		t.Fatal("invalid count changed success scheduling or reread handling")
	}
	for _, dir := range f.state.dirs() {
		b, err := os.ReadFile(filepath.Join(dir, resetHistoryFile)) //nolint:gosec
		if err != nil || validResetHistory(b) != nil {
			t.Fatal("invalid persisted expiry history", err)
		}
	}
}

func TestResetConfirmedSuccessSurvivesInvalidWindowCount(t *testing.T) {
	for _, count := range []string{"-1", "1.5", `"access-marker refresh-marker"`, "true", "{}", "[]", "999999999999999999999999999"} {
		t.Run(count, func(t *testing.T) {
			f := newResetFixture(t)
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })
			f.answer = `{"code":"reset","windows_reset":` + count + `}`
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
			if err != nil || !out.Restored || out.Quota == nil || !out.Quota.Complete {
				t.Fatalf("confirmed reset lost: restored=%v quota=%v err=%v", out.Restored, out.Quota, err)
			}
			if f.state.attempts.Load() != 1 || f.state.invalidCounts.Load() != 1 {
				t.Fatal("confirmed use or invalid count was not counted")
			}
			if len(f.state.spent) != 1 || !f.state.spent[f.acct.ID].Result.Restored || len(f.state.uses) != 1 || f.state.uses[0].Windows != 0 {
				t.Fatal("confirmed reset missing from valid weekly/history records")
			}
			for _, dir := range f.state.dirs() {
				for name, valid := range map[string]func([]byte) error{resetAutouseFile: validResetWeeks, resetHistoryFile: validResetHistory} {
					b, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec
					if err != nil || valid(b) != nil {
						t.Fatal("invalid persisted reset record", name, err)
					}
					if strings.Contains(string(b), "marker") || strings.Contains(string(b), "redeem_request_id") {
						t.Fatal("response data leaked into records")
					}
				}
			}
			weeklyEnd := f.clock.now().Add(3 * 24 * time.Hour)
			f.clock.add(11 * time.Minute)
			f.usage = resetUsage(100, resetWeek, weeklyEnd, "1")
			f.credits = `{"credits":[{"id":"second-distinct-card","status":"available"}]}`
			f.answer = `{"code":"reset","windows_reset":2}`
			if f.restore(t, contract.RestoreNoCandidate).Restored || f.consumes != 1 || len(f.state.uses) != 1 {
				t.Fatal("another card consumed in the same weekly window")
			}
			if !strings.Contains(logs.String(), `"level":"WARN"`) || !strings.Contains(logs.String(), `"level":"INFO"`) || strings.Contains(logs.String(), "marker") {
				t.Fatal("missing safe diagnostic or confirmed-success log")
			}
			for _, body := range f.bodies {
				if strings.Contains(logs.String(), body["redeem_request_id"]) {
					t.Fatal("request ID leaked into count diagnostic")
				}
			}
		})
	}
}
