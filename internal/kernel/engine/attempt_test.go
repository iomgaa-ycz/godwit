package engine

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func (f *fx) coolUntil(id string, d time.Duration) {
	f.t.Helper()
	err := f.acct.Fail(id, 1, "m", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(d)},
	}, false, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
}

func twoAccounts(f *fx) {
	f.accounts = []account.Account{
		{ID: "a1", Adapter: "up", Models: []string{"m"}},
		{ID: "a2", Adapter: "up", Models: []string{"m"}},
		{ID: "a3", Adapter: "up", Models: []string{"x"}},
	}
}

func TestNoCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, twoAccounts)
		defer f.stop()
		f.coolUntil("a1", 200*time.Second)
		f.coolUntil("a2", 90*time.Second+500*time.Millisecond)
		f.coolUntil("a3", 10*time.Second)
		rec := f.serve(false)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "91" {
			t.Fatalf("status %d, Retry-After %q; want 503, 91", rec.Code, rec.Header().Get("Retry-After"))
		}
		outcomes, _, _, _, _ := f.in.written()
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 90500 * time.Millisecond}
		if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
			t.Fatalf("outcome %+v, want %+v", outcomes, want)
		}
		if f.j.count("up.Send") != 0 {
			t.Fatal("sent")
		}
		recs := f.records()
		if fails := recordsOf(recs, contract.RecordCallFailure); len(fails) != 1 || fails[0].Seq != 0 || fails[0].Status != 503 {
			t.Fatalf("call failure records: %+v", fails)
		}
		if n := len(recordsOf(recs, contract.RecordAttempt)); n != 0 {
			t.Fatalf("%d attempt records with no attempt", n)
		}
	})
}

func TestExhaustedNoRetryAfterWhileAccountUsable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, twoAccounts)
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if try.Target.AccountID == "a1" {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Pushback: true}
			}
			return contract.Reply{}, &contract.Failure{Category: contract.Transient}
		}
		defer f.stop()
		rec := f.serve(false)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("status %d, Retry-After %q; want 503 and none", rec.Code, rec.Header().Get("Retry-After"))
		}
		outcomes, _, _, _, _ := f.in.written()
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}
		if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
			t.Fatalf("outcome %+v, want %+v", outcomes, want)
		}
		var sent []string
		_, snaps, _ := f.ups[0].sent()
		for _, sn := range snaps {
			sent = append(sent, sn.Target.AccountID)
		}
		if !reflect.DeepEqual(sent, []string{"a1", "a2", "a2", "a2"}) {
			t.Fatalf("sent to %v", sent)
		}
	})
}

func TestSkipsCoolingAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, twoAccounts)
		defer f.stop()
		f.coolUntil("a1", time.Minute)
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if _, snaps, _ := f.ups[0].sent(); len(snaps) != 1 || snaps[0].Target.AccountID != "a2" {
			t.Fatalf("sent with %+v", snaps)
		}
	})
}

func TestSkipsMisconfiguredAccounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoUp}, &fakeUpstream{f: f, name: "ghost", proto: protoIn})
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "ghost", Models: []string{"m"}},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}},
				{ID: "a3", Adapter: "up", Models: []string{"m"}},
			}
		})
		defer f.stop()

		f.dropPlugin("up-ghost")
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if _, snaps, _ := f.ups[0].sent(); len(snaps) != 1 || snaps[0].Target.AccountID != "a3" {
			t.Fatalf("sent with %+v", snaps)
		}
		if f.count(SlotEngine, "", EventAdapterMissing) != 1 || f.count(SlotEngine, "", EventTranslatorMissing) != 0 {
			t.Fatalf("counts %v", f.g.Counts())
		}
	})
}

func TestFourCategories(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    *contract.Failure
		want contract.Outcome
	}{
		{
			"transient", &contract.Failure{Category: contract.Transient},
			contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted},
		},
		{
			"pushback", &contract.Failure{Category: contract.Transient, Pushback: true},
			contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: time.Minute},
		},
		{
			"skip adapter", &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true},
			contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources},
		},
		{
			"source dead", &contract.Failure{Category: contract.SourceDead},
			contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 30 * time.Minute},
		},
		{
			"request rejected", &contract.Failure{Category: contract.RequestRejected, Status: http.StatusRequestEntityTooLarge, Message: "too big"},
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: http.StatusRequestEntityTooLarge, Message: "too big"},
		},
		{
			"result invalid", &contract.Failure{Category: contract.ResultInvalid, Message: "unparsable"},
			contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "unparsable"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, sendErr(tc.f))
				defer f.stop()
				rec := f.serve(false)
				if rec.Code != tc.want.StatusCode() {
					t.Fatalf("status %d, want %d", rec.Code, tc.want.StatusCode())
				}
				if outcomes, _, _, _, _ := f.in.written(); len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], tc.want) {
					t.Fatalf("outcome %+v, want %+v", outcomes, tc.want)
				}
			})
		})
	}
}

func TestFailureCoolsAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    *contract.Failure
		cool time.Duration
	}{
		{"source dead", &contract.Failure{Category: contract.SourceDead}, 30 * time.Minute},
		{"pushback", &contract.Failure{Category: contract.Transient, Pushback: true}, time.Minute},
		{"transient", &contract.Failure{Category: contract.Transient}, 0},
		{"request rejected", &contract.Failure{Category: contract.RequestRejected}, 0},
		{"advice", nil, 7 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				fail := tc.f
				if fail == nil {
					fail = &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{
						Scope: contract.CooldownAccount, Until: start.Add(7 * time.Minute),
					}}
				}
				f := newFx(t, sendErr(fail))
				defer f.stop()
				f.serve(false)
				back := func(at time.Time) bool {
					cands, _ := f.acct.Candidates("m", at, nil, nil)
					return len(cands) == 1
				}
				if tc.cool == 0 {
					if !back(start) {
						t.Fatal("cooled")
					}
					return
				}
				if back(start.Add(tc.cool - time.Nanosecond)) {
					t.Fatalf("back before %v", tc.cool)
				}
				if !back(start.Add(tc.cool)) {
					t.Fatalf("not back at %v", tc.cool)
				}
			})
		})
	}
}

func TestTranslationFailureCoolsModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) { f.translator.reqErr = errPlugin })
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
		if f.j.count("up2.Send") != 0 {
			t.Fatal("sent")
		}
		now := time.Now()
		if cands, _ := f.acct.Candidates("m", now, nil, nil); len(cands) != 0 {
			t.Fatal("model m not cooled")
		}
		if cands, _ := f.acct.Candidates("m2", now, nil, nil); len(cands) != 1 {
			t.Fatal("model m2 cooled too")
		}
		if cands, _ := f.acct.Candidates("m", now.Add(30*time.Minute), nil, nil); len(cands) != 1 {
			t.Fatal("model m not back after 30 minutes")
		}
	})
}

func TestQuotaSignals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		failed := &contract.QuotaSignal{ObservedAt: at, Windows: []contract.QuotaWindow{{Name: "5h", Used: 10}, {Name: "7d", Used: 1}}}
		closed := &contract.QuotaSignal{ObservedAt: at, Windows: []contract.QuotaWindow{{Name: "5h", Used: 20}}}
		f := newFx(t)
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			s := f.stream(content("a"), errEv(&contract.Failure{Category: contract.Transient, Quota: failed}))
			s.quota = closed
			return contract.Reply{Stream: s}, nil
		}
		defer f.stop()
		f.serve(true)
		cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		want := []contract.QuotaWindow{{Name: "5h", Used: 20}, {Name: "7d", Used: 1}}
		if len(cands) != 1 || !reflect.DeepEqual(cands[0].Info.Quota, want) {
			t.Fatalf("quota %+v, want %+v", cands, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		failed := &contract.QuotaSignal{ObservedAt: at, Windows: []contract.QuotaWindow{{Name: "5h", Used: 10}}}
		closed := &contract.QuotaSignal{ObservedAt: at.Add(-time.Second), Windows: []contract.QuotaWindow{{Name: "5h", Used: 20}, {Name: "1d", Used: 5}}}
		f := newFx(t)
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			s := f.stream(content("a"), errEv(&contract.Failure{Category: contract.Transient, Quota: failed}))
			s.quota = closed
			return contract.Reply{Stream: s}, nil
		}
		defer f.stop()
		f.serve(true)
		cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		want := []contract.QuotaWindow{{Name: "5h", Used: 10}, {Name: "1d", Used: 5}}
		if len(cands) != 1 || !reflect.DeepEqual(cands[0].Info.Quota, want) {
			t.Fatalf("quota %+v, want %+v", cands, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		at := time.Now()
		f := newFx(t)
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			s := f.stream(defaultEvents()...)
			s.quota = &contract.QuotaSignal{ObservedAt: at, Windows: []contract.QuotaWindow{{Name: "5h", Used: 1}}}
			s.quotaPanics = true
			return contract.Reply{Stream: s}, nil
		}
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if f.count(hook.SlotUpstream, "up-up", hook.EventDegraded) != 1 || f.count(hook.SlotUpstream, "up-up", hook.EventPanic) != 1 {
			t.Fatalf("counts %v", f.g.Counts())
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands[0].Info.Quota) != 0 {
			t.Fatalf("quota applied from a panicking Quota: %+v", cands[0].Info.Quota)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestReplyShape(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		reply  func(f *fx) (contract.Reply, *fakeStream)
	}{
		{"both", false, func(f *fx) (contract.Reply, *fakeStream) {
			s := f.stream(endEv())
			return contract.Reply{Result: defaultResult(), Stream: s}, s
		}},
		{"neither", false, func(*fx) (contract.Reply, *fakeStream) { return contract.Reply{}, nil }},
		{"stream for a whole call", false, func(f *fx) (contract.Reply, *fakeStream) {
			s := f.stream(endEv())
			return contract.Reply{Stream: s}, s
		}},
		{"result for a streamed call", true, func(*fx) (contract.Reply, *fakeStream) {
			return contract.Reply{Result: defaultResult()}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var s *fakeStream
				f := newFx(t, withMeter("m1"))
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					var r contract.Reply
					r, s = tc.reply(f)
					return r, nil
				}
				defer f.stop()
				if rec := f.serve(tc.stream); rec.Code != http.StatusInternalServerError {
					t.Fatalf("status %d, want 500", rec.Code)
				}
				if s != nil && s.closes != 1 {
					t.Fatal("the stream that came with a bad reply was not closed")
				}
				if f.count(hook.SlotUpstream, "up-up", hook.EventInternal) != 1 || f.closes("m1") != 1 {
					t.Fatalf("counts %v, journal %v", f.g.Counts(), f.j.all())
				}
			})
		})
	}
}

func TestTryRewrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.transforms = []*fakeTransform{
				{f: f, id: "rw1", try: func([]byte) ([]byte, error) { return nil, errPlugin }},
				{f: f, id: "rw2", try: func(b []byte) ([]byte, error) { return append(b, "+2"...), nil }},
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		_, snaps, _ := f.ups[0].sent()
		if want := body("m", false) + "+2"; len(snaps) != 1 || string(snaps[0].Request.Body) != want {
			t.Fatalf("adapter got %q, want %q", snaps[0].Request.Body, want)
		}
		if f.count(hook.SlotTransform, "rw1", hook.EventFailOpen) != 1 {
			t.Fatalf("counts %v", f.g.Counts())
		}
	})
}

func TestTranslated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated)
		defer f.stop()
		rec := f.serve(false)
		if rec.Code != http.StatusOK || rec.Body.String() != "t:hello" {
			t.Fatalf("whole: %d %q", rec.Code, rec.Body.String())
		}
		_, snaps, _ := f.ups[1].sent()
		if string(snaps[0].Request.Body) != "T:"+body("m", false) || snaps[0].Request.Protocol != protoUp {
			t.Fatalf("adapter got %q in %q", snaps[0].Request.Body, snaps[0].Request.Protocol)
		}
		rec = f.serve(true)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "t:hel\nt:lo\n") || !strings.HasSuffix(rec.Body.String(), "t:end\n") {
			t.Fatalf("streamed: %d %q", rec.Code, rec.Body.String())
		}
	})
	for _, tc := range []struct {
		name   string
		stream bool
		set    func(*fakeTranslator)
	}{
		{"result", false, func(tr *fakeTranslator) { tr.resultErr = errPlugin }},
		{"event", true, func(tr *fakeTranslator) { tr.eventErr = errPlugin }},
	} {
		t.Run(tc.name+" fails", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withTranslated, func(f *fx) { tc.set(f.translator) })
				defer f.stop()
				if rec := f.serve(tc.stream); rec.Code != http.StatusInternalServerError {
					t.Fatalf("status %d, want 500", rec.Code)
				}
				if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 {
					t.Fatal("an internal error cooled the account")
				}
			})
		})
	}
}

func TestAttemptUnchangedAfterSend(t *testing.T) {
	for _, stream := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withTranslated, withMeter("m1"))
			defer f.stop()
			if rec := f.serve(stream); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			tries, snaps, _ := f.ups[1].sent()
			if len(tries) != 1 || !reflect.DeepEqual(*tries[0], snaps[0]) {
				t.Fatalf("attempt changed after Send:\n%+v\nwas\n%+v", *tries[0], snaps[0])
			}
			if m := f.meters[0]; len(m.tries) != 1 || !reflect.DeepEqual(m.tries[0], snaps[0]) {
				t.Fatalf("the meter recorded another attempt: %+v", m.tries)
			}
		})
	}
}

func TestRequestTranslatorKeepsItsAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated)
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		want := body("m", false)

		tr := f.translator
		tr.mu.Lock()
		defer tr.mu.Unlock()
		if len(tr.reqTries) != 1 {
			t.Fatalf("Request was called %d times", len(tr.reqTries))
		}
		kept := tr.reqTries[0]
		if string(tr.reqBodies[0]) != want {
			t.Fatalf("the translator was given body %q, want the caller's %q", tr.reqBodies[0], want)
		}
		if string(kept.Request.Body) != want || kept.Request.Protocol != protoIn {
			t.Fatalf("after Send, the attempt the translator kept shows body %q and protocol %q; want %q and %q",
				kept.Request.Body, kept.Request.Protocol, want, protoIn)
		}

		_, snaps, _ := f.ups[1].sent()
		if len(snaps) != 1 || string(snaps[0].Request.Body) != "T:"+want || snaps[0].Request.Protocol != protoUp {
			t.Fatalf("what Send was given: %+v, want the translated body and the upstream's protocol", snaps)
		}
	})
}
