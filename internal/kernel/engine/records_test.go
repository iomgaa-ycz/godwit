package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func callRecords(records []contract.Record) []contract.Record {
	var out []contract.Record
	for _, rec := range records {
		if rec.Kind != contract.RecordAccountChange && rec.Kind != contract.RecordProcess {
			out = append(out, rec)
		}
	}
	return out
}

func endRecord(t *testing.T, f *fx) contract.Record {
	t.Helper()
	records := recordsOf(f.records(), contract.RecordCallEnd)
	if len(records) != 1 {
		t.Fatalf("call ends: %d", len(records))
	}
	return records[0]
}

func TestCallEndFields(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("meter"), func(f *fx) {
					f.auth.caller = &contract.Caller{KeyID: "caller-id", Tags: map[string]string{contract.TagProject: "work"}}
					f.opts.ExposeAccountHeader = true
					f.ups[0].send = func(_ context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						time.Sleep(2 * time.Second)
						h := http.Header{"X-Request-Id": {"request-7"}, "X-Godwit-Forged": {"discard"}}
						if stream {
							return contract.Reply{Header: h, Stream: f.stream(defaultEvents()...)}, nil
						}
						return contract.Reply{Header: h, Result: defaultResult()}, nil
					}
				})
				request := f.req(sessionBody("m", "session-one", 0, false, stream))
				request.Header.Set(contract.HeaderDeadline, "40")
				response := f.serveReq(request)
				rec := endRecord(t, f)
				r := rec.Call
				if rec.ProcessStart != f.eng.processStart || rec.CallID == "" || rec.Seq != 1 || rec.AccountID != "a1" || rec.Outcome != contract.OutcomeSuccess || rec.Status != 200 || rec.DirectKey || rec.Category != "" || rec.FirstEvent != 0 || rec.Generation != 0 {
					t.Fatalf("common fields: %+v", rec)
				}
				if r == nil || r.Start.Before(rec.ProcessStart) || rec.At.Sub(r.Start) != 2*time.Second || r.Project != "work" || r.KeyID != "caller-id" || r.DeclaredProject != "" || r.Session != "session-one" || r.Model != "m" || r.CallKind != kindName || r.Protocol != protoIn || r.Ingress != "ingress" || r.Stream != stream || r.CacheHit || r.Policy != "standard" || r.PolicySource != contract.PolicyFromStandard || r.Deadline != 40*time.Second || r.DeadlineSource != contract.DeadlineFromHeader || r.Stop != contract.CallStopAnswered || r.Reason != "" || r.Code != "" || r.Message != "" || r.RetryAfter != 0 || r.UpstreamErrorBody || r.Keepalives != 0 {
					t.Fatalf("call fields: %+v", r)
				}
				if stream == r.Released.IsZero() || len(r.Attempts) != 1 || len(r.Waits) != 0 || len(r.Skips) != 0 || r.OmittedAttempts+r.OmittedWaits+r.OmittedSkips != 0 {
					t.Fatalf("details: %+v", r)
				}
				if !reflect.DeepEqual(rec.Usage, use(3, 5)) {
					t.Fatalf("usage: %+v", rec.Usage)
				}
				for name, value := range r.SentHeaders {
					if response.Header().Get(name) != value || !strings.HasPrefix(strings.ToLower(name), "x-godwit-") {
						t.Fatalf("headers: %+v", r.SentHeaders)
					}
				}
				if r.SentHeaders[headerAccount] != "a1" || r.SentHeaders[headerCallID] != rec.CallID {
					t.Fatalf("headers: %+v", r.SentHeaders)
				}
				a := r.Attempts[0]
				if a.Seq != 1 || a.Round != 1 || a.Sub || a.Continues != 0 || a.Account != "a1" || a.Adapter != "up-up" || a.Model != "m" || a.UpstreamModel != "m" || a.Admission != contract.AdmissionImmediate || a.AdmissionWait != 0 || !a.Start.Equal(r.Start) || !a.Sent || a.FirstEvent != 2*time.Second || a.Generation != 0 || a.Reasks != 0 || a.End != contract.AttemptSuccess || a.StopReason != "" || a.Status != 0 || a.Category != "" || len(a.Marks) != 0 || a.Cooled != nil || a.Probe || a.Breaker != "" || a.Next != contract.NextAnswered || a.Judge != "" || a.RequestID != "request-7" || a.Error != "" || !reflect.DeepEqual(a.Usage, rec.Usage) {
					t.Fatalf("attempt fields: %+v", a)
				}
				old := recordsOf(f.obs.records(), contract.RecordAttempt)
				if len(old) != 1 || !old[0].ProcessStart.IsZero() || old[0].Call != nil || old[0].AccountChange != nil || old[0].Process != nil {
					t.Fatalf("legacy: %+v", old)
				}
			})
		})
	}
}

func TestCallEndOutcomesAndStops(t *testing.T) {
	failure := &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "bad", Raw: []byte(`{"error":"bad"}`), Protocol: protoIn}
	cases := []struct {
		name    string
		mods    []func(*fx)
		before  func(*testing.T, *fx)
		request func(*fx) *http.Request
		outcome contract.OutcomeKind
		stop    contract.CallStop
	}{
		{name: "answered", outcome: contract.OutcomeSuccess, stop: contract.CallStopAnswered},
		{name: "cache", mods: []func(*fx){withCache(defaultResult())}, outcome: contract.OutcomeSuccess, stop: contract.CallStopCacheHit},
		{name: "auth refused", request: func(f *fx) *http.Request { r := f.req(body("m", false)); r.Header.Del("X-Key"); return r }, outcome: contract.OutcomeRefused, stop: contract.CallStopRefused},
		{name: "policy refused", request: func(f *fx) *http.Request { return f.policyReq("missing") }, outcome: contract.OutcomeRefused, stop: contract.CallStopRefused},
		{name: "meter refused", mods: []func(*fx){withMeter("meter"), func(f *fx) { f.meters[0].reserveErr = &contract.Reject{Status: 403, Code: "limit"} }}, outcome: contract.OutcomeRefused, stop: contract.CallStopRefused},
		{name: "final failure", mods: []func(*fx){sendErr(failure)}, outcome: contract.OutcomeRequestRejected, stop: contract.CallStopFinalFailure},
		{name: "invalid", mods: []func(*fx){sendErr(&contract.Failure{Category: contract.ResultInvalid, Message: "invalid"})}, outcome: contract.OutcomeResultInvalid, stop: contract.CallStopFinalFailure},
		{name: "internal", mods: []func(*fx){sendErr(&contract.InternalError{Message: "broken"})}, outcome: contract.OutcomeInternal, stop: contract.CallStopInternal},
		{name: "no candidates", mods: []func(*fx){func(f *fx) { f.accounts = nil }}, outcome: contract.OutcomeRefused, stop: contract.CallStopRefused},
		{name: "retry budget", mods: []func(*fx){noRetries, sendErr(fail())}, outcome: contract.OutcomeExhausted, stop: contract.CallStopRetryBudget},
		{name: "round limit", mods: []func(*fx){withPolicy("p", contract.PolicyTable{RetryBudget: policyPtr(contract.Unlimited), MaxRounds: policyPtr(contract.Limit(1)), BackoffBase: policyPtr(time.Second)}), sendErr(fail())}, request: func(f *fx) *http.Request { return f.policyReq("p") }, outcome: contract.OutcomeExhausted, stop: contract.CallStopRoundLimit},
		{name: "failure limit", mods: []func(*fx){withPolicy("p", contract.PolicyTable{Transient: &contract.FailureRule{Retry: true, Count: true, MaxFailures: 1}}), sendErr(fail())}, request: func(f *fx) *http.Request { return f.policyReq("p") }, outcome: contract.OutcomeExhausted, stop: contract.CallStopFailureLimit},
		{name: "adapter full", mods: []func(*fx){sendErr(&contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true})}, outcome: contract.OutcomeExhausted, stop: contract.CallStopAdapterFull},
		{name: "wait too long", mods: []func(*fx){sendErr(pushedFor(time.Hour))}, outcome: contract.OutcomeExhausted, stop: contract.CallStopWaitTooLong},
		{name: "unsupported", mods: []func(*fx){withTranslated, func(f *fx) { f.translator.reqErr = &contract.Unsupported{Feature: "feature"} }}, outcome: contract.OutcomeRequestRejected, stop: contract.CallStopUnsupported},
		{name: "deadline", mods: []func(*fx){func(f *fx) {
			f.kind.deadline = time.Second
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				<-ctx.Done()
				return contract.Reply{}, ctx.Err()
			}
		}}, outcome: contract.OutcomeDeadline, stop: contract.CallStopDeadline},
		{name: "caller gone", request: func(f *fx) *http.Request {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return f.req(body("m", false)).WithContext(ctx)
		}, outcome: contract.OutcomeCanceled, stop: contract.CallStopCallerGone},
		{name: "admission full", mods: []func(*fx){limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueWait: time.Second})}, before: func(t *testing.T, f *fx) {
			p, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Release)
		}, outcome: contract.OutcomeExhausted, stop: contract.CallStopAdmissionFull},
		{name: "stalled", mods: []func(*fx){withPolicy("p", contract.PolicyTable{RetryBudget: policyPtr(contract.Unlimited), StallWindow: policyPtr(time.Second), OnFull: policyPtr(contract.FullWait), BackoffBase: policyPtr(time.Second), RoundWaitMax: policyPtr(contract.WaitLimit(time.Minute))}), sendErr(&contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true})}, request: func(f *fx) *http.Request { return f.policyReq("p") }, outcome: contract.OutcomeStalled, stop: contract.CallStopStalled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mods...)
				if tc.before != nil {
					tc.before(t, f)
				}
				request := f.req(body("m", false))
				if tc.request != nil {
					request = tc.request(f)
				}
				f.serveReq(request)
				r := endRecord(t, f)
				if r.Outcome != tc.outcome || r.Call.Stop != tc.stop {
					t.Fatalf("outcome=%s stop=%s, want %s %s", r.Outcome, r.Call.Stop, tc.outcome, tc.stop)
				}
				stats := r.Call.Stats
				if stats == nil || stats.Version != 1 || r.Call.Summaries != nil {
					t.Fatalf("stats %+v summaries %+v", stats, r.Call.Summaries)
				}
				if r.Outcome == contract.OutcomeSuccess {
					if stats.BlockedFailures != stats.FailedAttempts {
						t.Fatalf("blocked %d failed %d", stats.BlockedFailures, stats.FailedAttempts)
					}
				} else if stats.BlockedFailures != 0 {
					t.Fatalf("blocked %d on %s", stats.BlockedFailures, r.Outcome)
				}
				if tc.name == "final failure" && (!r.Call.UpstreamErrorBody || r.Call.Message != "bad" || r.Call.Code != "") {
					t.Fatalf("error delivery: %+v", r.Call)
				}
				if tc.name == "cache" && (r.Seq != 0 || len(r.Call.Attempts) != 0 || !reflect.DeepEqual(r.Usage, use(3, 5)) || r.AccountID != "") {
					t.Fatalf("cache: %+v", r)
				}
				if tc.name == "caller gone" && (r.Status != 499 || len(r.Call.SentHeaders) != 0 || r.Call.UpstreamErrorBody) {
					t.Fatalf("cancel: %+v", r)
				}
				if tc.name == "policy refused" && (r.Call.Policy != "" || r.Call.PolicySource != "") {
					t.Fatalf("policy: %+v", r.Call)
				}
			})
		})
	}
}

func TestCallRecordListsKeepFirstAndLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &run{trace: &callTrace{}}
		for i := 1; i <= 100; i++ {
			r.seq = i
			r.led.rounds = i
			at := &attempt{c: r}
			at.startRecord(false)
			r.recordWait(contract.WaitRound, "", 0, time.Now())
			r.recordSkip(fmt.Sprint(i), "m", contract.SkipCooling, "quota")
		}
		if len(r.trace.attempts) != 64 || len(r.trace.record.Waits) != 64 || len(r.trace.record.Skips) != 64 || r.trace.record.OmittedAttempts != 36 || r.trace.record.OmittedWaits != 36 || r.trace.record.OmittedSkips != 36 {
			t.Fatalf("bounds: %+v", r.trace.record)
		}
		for i, a := range r.trace.attempts {
			want := i + 1
			if i >= 32 {
				want = i + 37
			}
			if a.rec.Seq != want || r.trace.record.Skips[i].Account != fmt.Sprint(want) {
				t.Fatalf("item %d: %+v", i, a.rec)
			}
		}
	})
}

func TestCallRecordsNormalizeAndRedact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		secret := "fake-record-credential-value"
		f := newFx(t, func(f *fx) {
			f.accounts[0].Credential = contract.NewCredential([]byte(secret))
			f.accounts[0].Proxy = "http://fake-user:fake-password@proxy.invalid:8123"
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{}, &contract.Failure{
					Category: contract.RequestRejected, Status: 400,
					Message: "fallback " + secret, Protocol: protoIn, Raw: []byte("raw " + url.QueryEscape(secret) + " http://u:p@host.invalid/path?q=secret api_key: hidden 192.0.2.1 [2001:db8::1] proxy.invalid:8123 fake-user fake-password " + strings.Repeat("界", 600)),
					Header: http.Header{"X-Request-Id": {secret + " " + strings.Repeat("界", 200)}}, Err: errors.New("do-not-record-this-cause"),
				}
			}
		})
		f.serve(false)
		rec := endRecord(t, f)
		a := rec.Call.Attempts[0]
		if !strings.HasPrefix(a.Error, "raw ") || utf8.RuneCountInString(a.Error) != 501 || !strings.HasSuffix(a.Error, "…") || utf8.RuneCountInString(a.RequestID) != 129 || !strings.Contains(a.Error, "[redacted URL]") {
			t.Fatalf("text: %+v", a)
		}
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{secret, "hidden", "192.0.2.1", "2001:db8::1", "proxy.invalid", "fake-user", "fake-password", "do-not-record-this-cause"} {
			if strings.Contains(string(b), s) {
				t.Fatalf("record retained %q", s)
			}
		}
	})
}

func TestCallRecordWithoutObservers(t *testing.T) {
	f := newFx(t, func(f *fx) { f.noObserver = true })
	set, release := f.rt.Acquire()
	defer release()
	in, _ := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
	c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", false)))
	if c.trace != nil {
		t.Fatal("allocated collection with no observer")
	}
	c.serve()
	if len(f.obs.records()) != 0 {
		t.Fatal("unexpected records")
	}
	c.model = "m"
	if err := f.acct.Fail("a1", 1, "m", &contract.Failure{Category: contract.SourceDead}, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if view := c.view(time.Now()); len(view.skips) != 0 || view.omittedSkips != 0 {
		t.Fatalf("collected skips: %+v", view)
	}
}

func TestCallRecordSourcesAndEarlyIdentity(t *testing.T) {
	for _, mode := range []string{"header", "model", "standard", "policy deadline", "kind deadline", "auth denial", "key oversize", "model text"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := []func(*fx){withPolicy("p", contract.PolicyTable{}), func(f *fx) { f.kind.deadline = 7 * time.Second }}
				switch mode {
				case "model":
					mods = append(mods, func(f *fx) { f.opts.Models = map[string]ModelPolicy{"m": {Policy: "p"}} })
				case "policy deadline":
					mods = []func(*fx){withPolicy("p", contract.PolicyTable{Deadline: policyPtr(time.Duration(0))}), func(f *fx) { f.kind.deadline = time.Second }}
				case "auth denial":
					mods = append(mods, func(f *fx) {
						f.authResult = &contract.AuthVerdict{Reject: &contract.Reject{Status: 403, Code: "project_not_allowed"}, DeclaredProject: "untrusted-project", KeyID: "identified-key"}
					})
				case "key oversize":
					mods = append(mods, func(f *fx) { f.auth.caller = &contract.Caller{KeyID: strings.Repeat("界", 513)} })
				}
				f := newFx(t, mods...)
				request := f.req(body("m", false))
				if mode == "header" || mode == "policy deadline" {
					request.Header.Set(contract.HeaderPolicy, "p")
				}
				if mode == "model text" {
					data, err := json.Marshal(reqIR{Model: strings.Repeat("界", 260) + "\xff"})
					if err != nil {
						t.Fatal(err)
					}
					request = f.req(string(data))
				}
				f.serveReq(request)
				rec := endRecord(t, f)
				r := rec.Call
				switch mode {
				case "header":
					if r.PolicySource != contract.PolicyFromHeader {
						t.Fatalf("source %+v", r)
					}
				case "model":
					if r.PolicySource != contract.PolicyFromModel {
						t.Fatalf("source %+v", r)
					}
				case "standard":
					if r.PolicySource != contract.PolicyFromStandard {
						t.Fatalf("source %+v", r)
					}
				case "policy deadline":
					if r.Deadline != 0 || r.DeadlineSource != contract.DeadlineFromPolicy {
						t.Fatalf("deadline %+v", r)
					}
				case "kind deadline":
					if r.Deadline != 7*time.Second || r.DeadlineSource != contract.DeadlineFromKind {
						t.Fatalf("deadline %+v", r)
					}
				case "auth denial":
					if r.Project != "" || r.DeclaredProject != "untrusted-project" || r.KeyID != "identified-key" || rec.Seq != 0 || r.Policy != "" || r.DeadlineSource != "" || r.Code != "project_not_allowed" {
						t.Fatalf("auth record %+v", rec)
					}
				case "key oversize":
					if r.KeyID != "" || f.count(hook.SlotAuth, "auth", "invalid_record_field") != 1 {
						t.Fatalf("key validation %+v", r)
					}
				case "model text":
					if r.Model != strings.Repeat("界", 256)+"…" || !utf8.ValidString(r.Model) {
						t.Fatalf("model %q", r.Model)
					}
				}
			})
		})
	}
}

func TestContinuationRecordsRootEffectsAndWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, func(f *fx) {
			f.ups[1].send = func(_ context.Context, _ *contract.Call, attempt *contract.Attempt) (contract.Reply, error) {
				if attempt.Seq < 3 {
					return contract.Reply{Stream: f.stream(content("partial"), errEv(fail()))}, nil
				}
				return contract.Reply{Stream: f.stream(content("last"), errEv(&contract.Failure{Category: contract.Transient, Status: 429, Pushback: true}))}, nil
			}
		})
		f.serve(true)
		rec := endRecord(t, f)
		r := rec.Call
		if rec.Seq != 3 || len(r.Attempts) != 3 || r.Stop != contract.CallStopFinalFailure || len(r.Waits) != 2 || r.Released.IsZero() {
			t.Fatalf("continuation %+v", r)
		}
		for i, a := range r.Attempts {
			if i == 0 {
				if a.Cooled == nil || a.Cooled.Reason != "rate_limit" || a.Cooled.Scope != contract.CooldownAccount {
					t.Fatalf("root %+v", a)
				}
			} else if a.Cooled != nil || a.Probe || a.Breaker != "" || a.Continues != i || a.Admission != contract.AdmissionNone {
				t.Fatalf("continued %+v", a)
			}
			if i < 2 && a.Next != contract.NextContinued {
				t.Fatalf("next %+v", a)
			}
		}
		for i, w := range r.Waits {
			if w.Stage != contract.WaitContinuation || w.Account != "a1" || w.Seq != i+2 || w.Duration != time.Second<<i {
				t.Fatalf("wait %+v", w)
			}
		}
		changes := recordsOf(f.obs.records(), contract.RecordAccountChange)
		if len(changes) != 1 || changes[0].Seq != 1 || changes[0].CallID != rec.CallID || changes[0].AccountChange.Cause != contract.CauseAttempt {
			t.Fatalf("chain effects %+v", changes)
		}
	})
}

func TestAdmissionAndRoundWaitRecordActualTime(t *testing.T) {
	for _, mode := range []string{"queued", "rpm", "queued and rpm", "stopped", "round"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lim := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 70 * time.Second}
				if mode == "queued" || mode == "stopped" || mode == "round" {
					lim.MaxRPM = 0
				}
				f := newFx(t, limitedAccounts(lim))
				if mode == "round" {
					sends := 0
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						sends++
						if sends == 1 {
							return contract.Reply{}, &contract.Failure{Category: contract.Transient, Unreached: true}
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				} else {
					p, err := f.eng.admit.Admit(t.Context(), "a1", lim)
					if err != nil {
						t.Fatal(err)
					}
					switch mode {
					case "rpm":
						p.Release()
					case "stopped":
						defer p.Release()
					default:
						go func() { time.Sleep(2 * time.Second); p.Release() }()
					}
				}
				request := f.req(body("m", false))
				if mode == "stopped" {
					request.Header.Set(contract.HeaderDeadline, "1")
				}
				f.serveReq(request)
				r := endRecord(t, f).Call
				switch mode {
				case "queued":
					if len(r.Waits) != 1 || r.Waits[0].Stage != contract.WaitAdmission || r.Waits[0].Duration != 2*time.Second || r.Attempts[0].Admission != contract.AdmissionQueued {
						t.Fatalf("queue %+v", r)
					}
				case "rpm":
					if len(r.Waits) != 1 || r.Waits[0].Stage != contract.WaitRPM || r.Waits[0].Duration != 61*time.Second || r.Attempts[0].Admission != contract.AdmissionRPM {
						t.Fatalf("rpm %+v", r)
					}
				case "queued and rpm":
					if len(r.Waits) != 2 || r.Waits[0].Duration != 2*time.Second || r.Waits[1].Duration != 59*time.Second || r.Attempts[0].Admission != contract.AdmissionQueued || r.Attempts[0].AdmissionWait != 61*time.Second {
						t.Fatalf("combined %+v", r)
					}
				case "stopped":
					if len(r.Waits) != 1 || r.Waits[0].Duration != time.Second || r.Waits[0].Seq != 0 || len(r.Attempts) != 0 {
						t.Fatalf("stopped %+v", r)
					}
				case "round":
					if len(r.Waits) != 1 || r.Waits[0].Stage != contract.WaitRound || r.Waits[0].Duration <= 0 || r.Waits[0].Duration != r.Attempts[1].Start.Sub(r.Attempts[0].Start) || r.Attempts[0].Next != contract.NextRound {
						t.Fatalf("round %+v", r)
					}
				}
				if mode != "stopped" {
					for _, w := range r.Waits {
						if w.Stage != contract.WaitRound && w.Seq != 1 {
							t.Fatalf("wait seq %+v", w)
						}
					}
				}
			})
		})
	}
}

func TestSkippedCandidatesAreRecordedAtTheirSource(t *testing.T) {
	cases := []struct {
		name   string
		reason contract.SkipReason
		mods   []func(*fx)
		before func(*testing.T, *fx)
		cause  string
	}{
		{name: "cooling", reason: contract.SkipCooling, before: func(t *testing.T, f *fx) { coolFor(t, f, "a1", time.Hour) }},
		{name: "model cooling", reason: contract.SkipModelCooling, before: func(t *testing.T, f *fx) {
			if err := f.acct.Fail("a1", 1, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour), Reason: "model_unserved"}}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}, cause: "model_unserved"},
		{name: "locked", reason: contract.SkipCredentialLocked, before: func(t *testing.T, f *fx) {
			if err := f.acct.Fail("a1", 1, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "breaker open", reason: contract.SkipBreakerOpen, mods: []func(*fx){func(f *fx) { f.kind.roundWaitMax = 8 * time.Second }}, before: func(_ *testing.T, f *fx) { f.openBreaker("a1") }},
		{name: "breaker probing", reason: contract.SkipBreakerProbing, mods: []func(*fx){accountsFor("a1", "a2")}, before: func(_ *testing.T, f *fx) {
			f.openBreaker("a1")
			time.Sleep(time.Minute)
			f.eng.breakers.Enter("a1", 1, time.Now(), "other")
		}},
		{name: "adapter skipped", reason: contract.SkipAdapterSkipped, mods: []func(*fx){accountsFor("a1", "a2"), sendErr(&contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true})}, cause: "up"},
		{name: "adapter missing", reason: contract.SkipAdapterMissing, before: func(_ *testing.T, f *fx) { f.dropPlugin("up-up") }, cause: "up"},
		{name: "adapter failed", reason: contract.SkipAdapterFailed, before: func(_ *testing.T, f *fx) { f.ups[0].onProtocol = func() { panic("protocol failed") } }, cause: "up"},
		{name: "translator missing", reason: contract.SkipTranslatorMissing, before: func(_ *testing.T, f *fx) { f.ups[0].proto = protoUp }, cause: protoUp},
		{name: "queue wait", reason: contract.SkipQueueWait, mods: []func(*fx){limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueWait: time.Second})}, before: func(t *testing.T, f *fx) {
			p, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Release)
		}},
		{name: "rpm", reason: contract.SkipRPM, mods: []func(*fx){limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: time.Second})}, before: func(t *testing.T, f *fx) {
			p, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
			if err != nil {
				t.Fatal(err)
			}
			p.Release()
		}},
		{name: "queue full", reason: contract.SkipQueueFull, mods: []func(*fx){limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1})}, before: func(t *testing.T, f *fx) {
			p, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			t.Cleanup(func() {
				p.Release()
				if err := <-done; err != nil {
					t.Error(err)
				}
			})
			go func() {
				p2, err := f.eng.admit.Admit(context.Background(), "a1", f.accounts[0].Limits)
				if err == nil {
					p2.Release()
				}
				done <- err
			}()
			synctest.Wait()
		}},
		{name: "removed", reason: contract.SkipRemoved, mods: []func(*fx){limitedAccounts(admission.Limits{MaxConcurrency: 1})}, before: func(t *testing.T, f *fx) {
			p, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Release)
			go func() {
				time.Sleep(time.Second)
				if err := f.eng.Reload(t.Context(), RemoveAccount("a1")); err != nil {
					t.Error(err)
				}
			}()
		}},
		{name: "unusable", reason: contract.SkipUnusable, before: func(_ *testing.T, f *fx) {
			once := false
			f.ups[0].onProtocol = func() {
				if once {
					return
				}
				once = true
				a := f.acct.Accounts()[0]
				a.Settings = []byte(`{"revision":2}`)
				if err := f.eng.Reload(context.Background(), PutAccount(a)); err != nil {
					f.t.Error(err)
				}
			}
		}, cause: "changed"},
		{name: "breaker gate", reason: contract.SkipBreakerGate, before: func(_ *testing.T, f *fx) {
			once := false
			f.ups[0].onProtocol = func() {
				if !once {
					once = true
					f.openBreaker("a1")
				}
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mods...)
				began := time.Now()
				if tc.before != nil {
					tc.before(t, f)
				}
				f.serve(false)
				r := endRecord(t, f).Call
				var matching []contract.SkipRecord
				for _, skip := range r.Skips {
					if skip.Reason == tc.reason {
						matching = append(matching, skip)
					}
				}
				if len(matching) != 1 || matching[0].Cause != tc.cause || matching[0].Model != "m" {
					t.Fatalf("skips %+v, want %s cause %q", r.Skips, tc.reason, tc.cause)
				}
				if tc.reason == contract.SkipCooling || tc.reason == contract.SkipModelCooling || tc.reason == contract.SkipBreakerOpen {
					if matching[0].Until.IsZero() {
						t.Fatal("missing until")
					}
				}
				if until := matching[0].Until.Sub(began); tc.reason == contract.SkipBreakerOpen && until != 15*time.Second {
					t.Fatalf("the skip ends %v after the opening, want the advanced 15s", until)
				}
			})
		})
	}
}

func TestQuotaRestoreWaitRecordAndCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probe := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			time.Sleep(3 * time.Second)
			return contract.RestoreResult{Restored: true}, nil
		}}
		f := newRestoreFx(t, probe)
		coolFor(t, f, "a1", time.Hour)
		f.serve(false)
		rec := endRecord(t, f)
		if len(rec.Call.Waits) != 1 || rec.Call.Waits[0].Stage != contract.WaitQuotaRestore || rec.Call.Waits[0].Duration != 3*time.Second || rec.Call.Waits[0].Account != "a1" || rec.Call.Waits[0].Seq != 0 {
			t.Fatalf("waits %+v", rec.Call.Waits)
		}
		var cleared []contract.Record
		for _, change := range recordsOf(f.obs.records(), contract.RecordAccountChange) {
			if change.AccountChange.Transition == contract.TransitionCooldownCleared {
				cleared = append(cleared, change)
			}
		}
		if len(cleared) != 1 || cleared[0].CallID != rec.CallID || cleared[0].Seq != 0 || cleared[0].AccountChange.Cause != contract.CauseRestoreCall {
			t.Fatalf("cleared %+v", cleared)
		}
	})
}

func TestProbeReturnedAndEmptyReaskRecords(t *testing.T) {
	t.Run("probe unsupported", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withTranslated, func(f *fx) { f.translator.reqErr = &contract.Unsupported{Feature: "feature"} })
			f.openBreaker("a1")
			time.Sleep(time.Minute)
			f.serve(false)
			r := endRecord(t, f).Call
			if len(r.Attempts) != 1 || !r.Attempts[0].Probe || r.Attempts[0].Breaker != contract.BreakerProbeReturned || r.Attempts[0].End != contract.AttemptUnsupported || r.Attempts[0].Sent {
				t.Fatalf("attempts %+v", r.Attempts)
			}
		})
	})
	t.Run("empty reask", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sends := 0
			f := newFx(t, continuationFixture, func(f *fx) {
				f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					sends++
					if sends == 1 {
						return contract.Reply{Stream: f.stream(errEv(emptyFailure()))}, nil
					}
					return contract.Reply{Stream: f.stream(content("answer"), endEv())}, nil
				}
			})
			f.serve(true)
			r := endRecord(t, f).Call
			if len(r.Attempts) != 1 || r.Attempts[0].Reasks != 1 || len(r.Waits) != 0 || r.Attempts[0].Start != r.Start {
				t.Fatalf("reask %+v", r)
			}
		})
	})
}

func TestCallRecordPanicAndUnmatchedRoute(t *testing.T) {
	t.Run("panic", func(t *testing.T) {
		f := newFx(t)
		f.eng.accounts = nil
		func() {
			defer func() {
				if recover() == nil {
					t.Error("expected engine panic")
				}
			}()
			f.serve(false)
		}()
		r := endRecord(t, f)
		if r.Outcome != contract.OutcomeInternal || r.Call.Stop != contract.CallStopInternal {
			t.Fatalf("panic record %+v", r)
		}
	})
	t.Run("unmatched", func(t *testing.T) {
		f := newFx(t)
		request := f.req("")
		request.URL.Path = "/missing"
		f.serveReq(request)
		if len(recordsOf(f.records(), contract.RecordCallEnd)) != 0 {
			t.Fatal("unmatched route became a call")
		}
	})
}

func TestDirectCallRecordAndEarlyDirectKeyRefusal(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		t.Run(fmt.Sprint(allowed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, func(f *fx) { f.opts.AllowDirectKeys = allowed })
				f.serveReq(f.directReq("m", false))
				r := endRecord(t, f)
				if !r.DirectKey {
					t.Fatal("direct-key marker missing")
				}
				if allowed {
					if r.AccountID != "t1" || len(r.Call.Attempts) != 1 || r.Call.Attempts[0].Admission != contract.AdmissionNone {
						t.Fatalf("direct record %+v", r)
					}
				} else if r.Call.Stop != contract.CallStopRefused || r.Seq != 0 {
					t.Fatalf("denial %+v", r)
				}
				if holdsKey(r, upKey) || holdsKey(r, poolKey) {
					t.Fatal("credential retained in record")
				}
			})
		})
	}
}

func TestKeepaliveAndResponseAccountAreRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: timed(ctx, []contract.Event{content("answer"), endEv()}, 16*time.Second)}, nil
			}
		})
		f.serve(true)
		r := endRecord(t, f)
		if r.Call.Keepalives < 1 || r.AccountID != "a1" || r.Call.SentHeaders[headerCallID] != r.CallID || r.Call.Released.IsZero() {
			t.Fatalf("keepalive %+v call %+v", r, r.Call)
		}
	})
}
