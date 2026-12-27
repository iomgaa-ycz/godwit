package engine

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func safetyRefusal(message string) *contract.Failure {
	return &contract.Failure{Category: contract.ResultInvalid, Refused: true, Status: 403, Message: message}
}

func TestRefusalHeldStreamFailsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				sent.add(at.Target.AccountID)
				if at.Target.AccountID == "a1" {
					return contract.Reply{Stream: timed(ctx, []contract.Event{thought("discarded"), endEv()})}, nil
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				if len(ans.Events) == 2 {
					return ans, safetyRefusal("first refusal")
				}
				return ans, nil
			}
		})
		rec := f.serve(true)
		if rec.Code != 200 {
			t.Errorf("status=%d; asked=%v", rec.Code, sent.sent())
		}
		sent.want(t, "a1", "a2")
		if rec.Body.String() != "head\nhel\nlo\nusage\nend\n" {
			t.Fatal("held refusal leaked or winner was changed")
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestRefusalWholeFailsOverAndCompletesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), withCache(nil), func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				sent.add(at.Target.AccountID)
				res := defaultResult()
				res.Payload = at.Target.AccountID
				return contract.Reply{Result: res}, nil
			}
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				if ans.Result.Payload == "a1" {
					return ans, safetyRefusal("first refusal")
				}
				return ans, nil
			}
		})
		rec := f.serve(false)
		if rec.Code != 200 {
			t.Errorf("status=%d; asked=%v", rec.Code, sent.sent())
		}
		sent.want(t, "a1", "a2")
		if f.j.count("kind.Complete") != 2 || f.j.count("cache.Store") != 1 {
			t.Fatalf("completion=%d stores=%d", f.j.count("kind.Complete"), f.j.count("cache.Store"))
		}
		if len(f.cache.stored) != 1 || f.cache.stored[0].Payload != "a2" {
			t.Fatal("cache did not store the winning answer only")
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestWholeLongFallbackProductiveTimeBeforeSubAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		table := fallbackOnline()
		table.StallWindow = policyPtr(time.Second)
		table.Transient.Count = true
		f := newFx(t, withPolicy("online", table), withModels(map[string]ModelPolicy{
			"m": {Policy: "online", Fallback: []string{"f"}},
		}), func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}},
				{ID: "b1", Adapter: "up", Models: []string{"f"}},
			}
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				phase := "top"
				if at.Sub {
					phase = "sub"
				}
				sent.add(at.Target.AccountID + "/" + phase)
				if at.Sub {
					time.Sleep(300 * time.Millisecond)
					return contract.Reply{Result: defaultResult()}, nil
				}
				if at.Target.AccountID == "a1" {
					time.Sleep(100 * time.Millisecond)
					return contract.Reply{}, fail()
				}
				time.Sleep(2 * time.Second)
				return contract.Reply{Result: defaultResult()}, nil
			}
			f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				time.Sleep(200 * time.Millisecond)
				res, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
				if err != nil {
					return ans, fmt.Errorf("sub: %w", err)
				}
				return contract.Answer{Result: res}, nil
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)
		if o.Kind != contract.OutcomeSuccess {
			t.Errorf("outcome=%s reason=%s attempts=%v productive=%v, want success after productive fallback", o.Kind, o.Reason, sent.sent(), c.led.productive)
		}
		sent.want(t, "a1/top", "b1/top", "a1/sub")

		if c.led.productive != 2400*time.Millisecond || f.count(SlotEngine, "", EventStalled) != 0 {
			t.Errorf("productive=%v stalled=%d, want 2.4s and 0", c.led.productive, f.count(SlotEngine, "", EventStalled))
		}
	})
}

func TestWholeProductiveTimeAcrossRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				duration := 200 * time.Millisecond
				if at.Target.AccountID == "a2" {
					duration = 300 * time.Millisecond
				}
				time.Sleep(duration)
				res := defaultResult()
				res.Payload = at.Target.AccountID
				return contract.Reply{Result: res}, nil
			}
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				time.Sleep(50 * time.Millisecond)
				if ans.Result.Payload == "a1" {
					return ans, safetyRefusal("filtered")
				}
				return ans, nil
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)

		if o.Kind != contract.OutcomeSuccess || c.led.productive != 500*time.Millisecond {
			t.Fatalf("outcome=%s productive=%v, want success and 500ms", o.Kind, c.led.productive)
		}
	})
}

func TestRefusalOutcomeHeadersFollowFinalFailure(t *testing.T) {
	for _, source := range []string{"send", "complete", "sub", "sub replaced", "ordinary"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				header := upHeaders()
				f := newFx(t, func(f *fx) {
					f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if source == "send" || at.Sub {
							failure := safetyRefusal("filtered")
							failure.Header = header
							return contract.Reply{}, failure
						}
						return contract.Reply{Result: defaultResult(), Header: header}, nil
					}
					f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
						if source == "sub" || source == "sub replaced" {
							_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
							if err == nil {
								t.Fatal("sub-attempt should refuse")
							}
							if source == "sub" {
								return ans, err //nolint:wrapcheck
							}
						}
						if source == "complete" {
							return ans, safetyRefusal("filtered")
						}
						return ans, &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest}
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, false)
				o := c.handle()
				c.close(o)
				if o.Kind != contract.OutcomeRequestRejected || o.StatusCode() != 400 {
					t.Fatalf("outcome=%+v", o)
				}
				want := map[string]string{"X-Proto-Request-Id": "proto-req-1"}
				if source == "ordinary" || source == "sub replaced" {
					want["Retry-After"] = "3"
					wantHeaders(t, c.w.Header(), want)
				} else {
					wantHeaders(t, c.w.Header(), want, "Retry-After")
				}
				if header.Get("Retry-After") != "3" || c.latest.header.Get("Retry-After") != "3" {
					t.Fatal("shared upstream header was changed")
				}
			})
		})
	}
}
