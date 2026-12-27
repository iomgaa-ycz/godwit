package codex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestManualResetIgnoresAutomaticRestrictionsAndPersistsBeforeConsume(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	s := f.acct.Settings.(settings)
	s.AutoReset = ""
	f.acct.Settings = s
	f.state.spent["a"] = resetSpent{Until: now.Add(resetWeek), At: now.Add(-time.Minute), Result: contract.RestoreResult{Restored: true}}
	f.state.weekNext["a"] = now.Add(time.Hour)
	f.state.expiryNext["a"] = now.Add(time.Hour)
	f.state.blockedUntil = now.Add(resetWeek)
	before := f.state.spent["a"]
	f.usage = resetUsage(0, 5*time.Hour, now.Add(time.Hour), "1")
	f.consumeAt = func(_ int, _ map[string]string) (int, string) {
		records, err := decodeManual(resetReadFile(t, filepath.Join(f.state.dirs()[0], resetManualFile)))
		if err != nil || len(records) != 1 || records[0].Result != "pending" {
			t.Error("consume happened before durable pending record")
		}
		return 200, `{"code":"reset","windows_reset":2}`
	}
	out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual)
	if err != nil || !out.Restored || out.Quota == nil || f.consumes != 1 {
		t.Fatal(out, err, f.consumes)
	}
	if !reflect.DeepEqual(before, f.state.spent["a"]) || !f.state.weekNext["a"].Equal(now.Add(time.Hour)) || len(f.state.uses) != 0 {
		t.Fatal("manual reset changed automatic records or scheduling")
	}
	records, err := decodeManual(resetReadFile(t, filepath.Join(f.state.dirs()[0], resetManualFile)))
	if err != nil || len(records) != 1 || records[0].Result != "reset" || records[0].Windows != 2 {
		t.Fatal(records, err)
	}
	info, err := os.Stat(filepath.Join(f.state.dirs()[0], resetManualFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("manual permissions", info, err)
	}
	if _, err := os.Stat(filepath.Join(f.state.dirs()[0], resetHistoryFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("manual wrote automatic history")
	}
}

func TestManualResetRetainsCurrentRecordAcrossHistoryPruning(t *testing.T) {
	for _, history := range []int{1, 200} {
		for _, result := range []string{"reset", "no_credit", "unknown"} {
			t.Run(fmt.Sprintf("%d/%s", history, result), func(t *testing.T) {
				f := newResetFixture(t)
				now := f.clock.now()
				for i := range history {

					at := now.Add(-90*24*time.Hour + time.Second + time.Duration(i%2)*2*time.Second)
					f.state.manual = append(f.state.manual, manualReset{AccountID: fmt.Sprintf("old-%d", i), At: at, Result: "reset"})
				}
				if err := f.state.saveManual(f.state.dirs()); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(f.state.dirs()[0], resetManualFile)
				f.consumeAt = func(_ int, _ map[string]string) (int, string) {
					records, err := decodeManual(resetReadFile(t, path))
					if err != nil || len(records) != min(history+1, 200) || records[len(records)-1].Result != "pending" {
						t.Error("current pending record lost before consume", err)
					}
					f.clock.add(2 * time.Second)
					if result == "unknown" {
						return 500, `{"code":"reset"}`
					}
					return 200, fmt.Sprintf(`{"code":%q,"windows_reset":2}`, result)
				}
				f.usageAt = func(n int) (int, string) {
					if n == 2 && result == "reset" {
						records, err := decodeManual(resetReadFile(t, path))
						if err != nil || len(records) != 1+history/2 || records[len(records)-1].Result != "reset" || records[len(records)-1].Windows != 2 {
							t.Error("confirmed reset not durable before quota reread", err)
						}
						f.clock.add(2 * time.Second)
					}
					return 200, resetUsage(0, resetWeek, f.clock.now().Add(time.Hour), "1")
				}
				out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual)
				if out.Restored != (result == "reset") || (err == nil) != (result == "reset") || errors.Is(err, contract.ErrRestoreUncertain) != (result == "unknown") || f.consumes != 1 {
					t.Fatal(out, err, f.consumes)
				}
				if result == "reset" && (out.Quota == nil || len(out.Quota.Windows) != 1 || out.Quota.Windows[0].Used != 0 || f.reads != 2) {
					t.Fatal("confirmed reset did not return the new quota", out, f.reads)
				}
				records, decodeErr := decodeManual(resetReadFile(t, path))
				if decodeErr != nil || !reflect.DeepEqual(records, f.state.manual) || len(records) == 0 {
					t.Fatal("memory and durable records diverged", records, decodeErr)
				}
				current := records[len(records)-1]
				wantWindows := 0
				wantRecords := 1 + history/2
				if result == "reset" {
					wantWindows, wantRecords = 2, 1
				}
				if current.AccountID != "a" || current.Result != result || current.Windows != wantWindows || !current.At.Equal(f.clock.now()) || len(records) != wantRecords {
					t.Fatal("current result lost or applied to a historical record", records)
				}
				if result == "unknown" {
					if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); !errors.Is(err, contract.ErrRestoreUncertain) || f.consumes != 1 {
						t.Fatal("uncertain result allowed a second consume", err, f.consumes)
					}
				}
			})
		}
	}
}

func TestManualResetClassifiesOutcomesAndPreventsUnknownRetry(t *testing.T) {
	for _, tc := range []struct {
		answer    string
		status    int
		result    string
		uncertain bool
	}{{`{"code":"reset"}`, 200, "reset", false}, {`{"code":"nothing_to_reset"}`, 200, "nothing_to_reset", false}, {`{"code":"no_credit"}`, 200, "no_credit", false}, {`{"code":"already_redeemed"}`, 200, "already_redeemed", false}, {`{"code":"opaque-secret-value"}`, 200, "unrecognized", false}, {`{`, 200, "unknown", true}, {`{"code":"reset"}`, 500, "unknown", true}, {`{"code":"reset"}`, 401, "unknown", true}} {
		t.Run(fmt.Sprintf("%s_%d", tc.result, tc.status), func(t *testing.T) {
			f := newResetFixture(t)
			f.answer = tc.answer
			f.consumeStatus = tc.status
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual)
			if out.Restored != (tc.result == "reset") || errors.Is(err, contract.ErrRestoreUncertain) != tc.uncertain || (err == nil) != (tc.result == "reset") {
				t.Fatal(out, err)
			}
			if len(f.state.manual) != 1 || f.state.manual[0].Result != tc.result {
				t.Fatal(f.state.manual)
			}
			b := resetReadFile(t, filepath.Join(f.state.dirs()[0], resetManualFile))
			if strings.Contains(string(b), "opaque-secret-value") || err != nil && strings.Contains(err.Error(), "opaque-secret-value") {
				t.Fatal("opaque code escaped")
			}
			if tc.uncertain {
				count := f.consumes
				if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); !errors.Is(err, contract.ErrRestoreUncertain) || f.consumes != count {
					t.Fatal("unknown allowed a new consume", err)
				}
			}
		})
	}
}

func TestManualResetRefusesUnsupportedNoCreditAndFailedPersistence(t *testing.T) {
	for _, mode := range []string{"base", "zero", "empty list", "bad directory", "second directory", "preserve failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newResetFixture(t)
			switch mode {
			case "base":
				s := f.acct.Settings.(settings)
				s.BaseURL = strings.TrimSuffix(s.BaseURL, "/codex")
				f.acct.Settings = s
			case "zero":
				f.usage = resetUsage(0, time.Hour, f.clock.now().Add(time.Hour), "0")
			case "empty list":
				f.credits = `{"credits":[]}`
			case "bad directory", "second directory", "preserve failure":
				bad := t.TempDir()
				if err := os.Mkdir(filepath.Join(bad, resetManualFile), 0o700); err != nil {
					t.Fatal(err)
				}
				good := f.state.dirs()[0]
				f.state.dirs = func() []string {
					if mode == "second directory" {
						return []string{good, bad}
					}
					return []string{bad}
				}
			}
			if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); err == nil || f.consumes != 0 {
				t.Fatal("unsafe consume", err, f.consumes)
			}
		})
	}
}

func TestManualResetCancellationBeforeAndAfterDispatch(t *testing.T) {
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			f := newResetFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if phase == "before" {
				f.state.now = func() time.Time {
					if len(f.state.manual) > 0 && f.state.manual[0].Result == "pending" {
						cancel()
					}
					return f.clock.now()
				}
			} else {
				f.consumeAt = func(_ int, _ map[string]string) (int, string) { cancel(); return 200, `{"code":"reset"}` }
			}
			out, err := f.a.RestoreQuota(ctx, f.acct, contract.RestoreManual)
			if phase == "before" {
				if err == nil || f.consumes != 0 || f.state.manual[0].Result != "canceled" {
					t.Fatal("canceled request dispatched", out, err)
				}
			} else if err != nil || !out.Restored || out.Quota == nil {
				t.Fatal("consume or reread canceled after irreversible dispatch", out, err)
			}
		})
	}
}

func TestManualResetSeesAutomaticSuccessWhileWaitingAndUnknownAge(t *testing.T) {
	f := newResetFixture(t)
	f.state.mu.Lock()
	entered := make(chan struct{})
	asked := f.clock.now()
	f.state.now = func() time.Time {
		select {
		case <-entered:
		default:
			close(entered)
		}
		return f.clock.now()
	}
	done := make(chan error, 1)
	go func() {
		out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual)
		if !out.Restored && err == nil {
			err = errors.New("success not reused")
		}
		done <- err
	}()
	<-entered
	f.clock.add(time.Second)
	f.state.uses = []resetUse{{AccountID: "a", At: asked.Add(time.Second), Reason: "expiring"}}
	f.state.mu.Unlock()
	if err := <-done; err != nil || f.consumes != 0 {
		t.Fatal(err, f.consumes)
	}
	f.state.uses = nil
	f.state.manual = []manualReset{{AccountID: "a", At: f.clock.now().Add(-59 * time.Minute), Result: "unknown"}}
	if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); !errors.Is(err, contract.ErrRestoreUncertain) {
		t.Fatal(err)
	}
	f.clock.add(2 * time.Minute)
	if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); err != nil || f.consumes != 1 {
		t.Fatal(err, f.consumes)
	}
}

func TestManualHistoryLoadRetentionCopiesAndAutomaticRecovery(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	first, second := t.TempDir(), t.TempDir()
	resetPut(t, filepath.Join(first, resetManualFile), []manualReset{{AccountID: "a", At: now, Result: "pending"}, {AccountID: "old", At: now.Add(-91 * 24 * time.Hour), Result: "reset"}})
	f.state.apply([]string{first})
	if len(f.state.manual) != 1 || f.state.manual[0].Result != "unknown" {
		t.Fatal("residual pending not converted or expired history kept", f.state.manual)
	}
	resetPut(t, filepath.Join(second, resetManualFile), []manualReset{{AccountID: "foreign", At: now, Result: "reset"}})
	f.state.apply([]string{first, second})
	if strings.Contains(string(resetReadFile(t, filepath.Join(second, resetManualFile))), "foreign") {
		t.Fatal("reloaded joining directory instead of copying process records")
	}
	f.state.manual = []manualReset{}
	for i := range 205 {
		f.state.manual = append(f.state.manual, manualReset{AccountID: "a", At: now.Add(time.Duration(i) * time.Second), Result: "reset"})
	}
	if err := f.state.saveManual([]string{first, second}); err != nil || len(f.state.manual) != 200 {
		t.Fatal(err, len(f.state.manual))
	}

	f.state.manual = []manualReset{{AccountID: "a", At: now.Add(-time.Hour), Result: "reset"}}
	f.usage = resetUsage(0, resetWeek, now.Add(time.Hour), "2")
	out := f.restore(t, contract.RestoreNoCandidate)
	if !out.Restored || f.consumes != 0 {
		t.Fatal("late cooldown could not recover from manual reset", out)
	}
	f.state.weekNext = map[string]time.Time{}
	f.usage = resetUsage(100, resetWeek, now.Add(time.Hour), "2")
	if out := f.restore(t, contract.RestoreNoCandidate); !out.Restored || f.consumes != 1 {
		t.Fatal("manual reset incorrectly consumed weekly allowance", out)
	}
}

func TestManualPendingWriteFailureInOneActiveDirectoryNeverConsumes(t *testing.T) {
	f := newResetFixture(t)
	good, bad := f.state.dirs()[0], t.TempDir()
	f.state.dirs = func() []string { return []string{good, bad} }
	removed := false
	f.state.now = func() time.Time {
		if !removed && len(f.state.manual) > 0 && f.state.manual[0].Result == "pending" {

			removed = true
			if err := os.Remove(bad); err != nil {
				t.Error(err)
			}
		}
		return f.clock.now()
	}
	if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); err == nil || f.consumes != 0 {
		t.Fatal("consume after partial pending write", err)
	}
	records, err := decodeManual(resetReadFile(t, filepath.Join(good, resetManualFile)))
	if err != nil || len(records) != 1 || records[0].Result != "canceled" {
		t.Fatal("good directory retained a pending action that was never sent", records, err)
	}
}

func TestManualConsumeTransportBoundAndUnknown(t *testing.T) {
	for _, failure := range []string{"network", "body", "timeout"} {
		t.Run(failure, func(t *testing.T) {
			f := newResetFixture(t)
			base := f.a.resetClient.Transport
			f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/consume") {
					deadline, ok := r.Context().Deadline()
					remaining := time.Until(deadline)
					if !ok || remaining <= 0 || remaining > 2*time.Minute {
						t.Error("consume missing independent two-minute bound")
					}
					if failure == "body" {
						return &http.Response{StatusCode: 200, Header: http.Header{}, Body: resetBadBody{}}, nil
					}
					if failure == "timeout" {
						return nil, context.DeadlineExceeded
					}
					return nil, errors.New("opaque transport marker")
				}
				return base.RoundTrip(r)
			})
			if _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); !errors.Is(err, contract.ErrRestoreUncertain) || len(f.state.manual) != 1 || f.state.manual[0].Result != "unknown" {
				t.Fatal(err, f.state.manual)
			}
		})
	}
}

func TestManualDamagedBytesArePreservedBeforeReplacement(t *testing.T) {
	f := newResetFixture(t)
	dir := f.state.dirs()[0]
	path := filepath.Join(dir, resetManualFile)
	resetBad(t, path)
	if out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreManual); err != nil || !out.Restored {
		t.Fatal(out, err)
	}
	resetAside(t, path, 1)
	records, err := decodeManual(resetReadFile(t, path))
	if err != nil || len(records) != 1 || records[0].Result != "reset" {
		t.Fatal(records, err)
	}
}
