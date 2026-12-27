package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestDirectKeyFlagWithoutAKeyIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(f *fx)
		req  func(r *http.Request)
	}{
		{"flag true, no key", nil, func(r *http.Request) { r.Header.Set(contract.HeaderDirectKey, "true") }},
		{"flag with another value", nil, func(r *http.Request) { r.Header.Set(contract.HeaderDirectKey, "yes") }},
		{"flag with no value", nil, func(r *http.Request) { r.Header.Set(contract.HeaderDirectKey, "") }},
		{
			"flag in the envelope in another spelling",
			func(f *fx) { f.in.header = http.Header{"x-godwit-direct-key": {"true"}} },
			func(*http.Request) {},
		},
		{
			"the ingress fills an empty credential",
			func(f *fx) { f.in.upstreamKey = contract.NewCredential(nil) },
			func(r *http.Request) { r.Header.Set(contract.HeaderDirectKey, "true") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), withDirect, func(f *fx) {
					if tc.mod != nil {
						tc.mod(f)
					}
				})
				defer f.stop()
				r := f.req(body("m", false))
				tc.req(r)
				rec := f.serveReq(r)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status %d, want 400; journal %v", rec.Code, f.j.all())
				}
				outcomes, _, _, _, _ := f.in.written()
				if len(outcomes) != 1 || outcomes[0].Kind != contract.OutcomeRefused || outcomes[0].Code != "direct_key_missing" {
					t.Fatalf("outcomes %+v, want one refusal with the code direct_key_missing", outcomes)
				}
				if f.j.count("auth.Authenticate") != 0 || f.j.count("up.Send") != 0 || f.j.count("m1.Reserve") != 0 {
					t.Fatalf("the call went on: %v", f.j.all())
				}
				if n := f.count(SlotEngine, "", EventDirectKeyFlagWithoutKey); n != 1 {
					t.Fatalf("the refusal was counted %d times, want 1", n)
				}

				var lines []string
				for _, l := range strings.Split(f.logs.String(), "\n") {
					if strings.Contains(l, "flag for an upstream key of its own and no upstream key") {
						lines = append(lines, l)
					}
				}
				if len(lines) != 1 || !strings.Contains(lines[0], `"level":"WARN"`) {
					t.Fatalf("the refusal was not logged once at warn level: %q\n%s", lines, f.logs.String())
				}
			})
		})
	}

	t.Run("flag and key", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect)
			defer f.stop()
			r := f.directReq("m", false)
			r.Header.Set(contract.HeaderDirectKey, "true")
			if rec := f.serveReq(r); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
		})
	})
}

func TestDirectKeyRoutingIgnoresTheCallsOwnMark(t *testing.T) {
	sentTo := func(f *fx) (ids []string, creds []string) {
		f.ups[0].mu.Lock()
		defer f.ups[0].mu.Unlock()
		for _, a := range f.ups[0].accts {
			ids = append(ids, a.ID)
			creds = append(creds, string(a.Credential.Reveal()))
		}
		return ids, creds
	}

	t.Run("a sub-attempt after the kind cleared the mark", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, func(f *fx) {
				f.kind.complete = func(ctx context.Context, call *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					call.DirectKey = false
					res, err := sub.SubAttempt(ctx, reqIR{Model: "m", Text: "again"})
					if err != nil {
						return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
					}
					return contract.Answer{Result: res}, nil
				}
			})
			defer f.stop()
			if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			ids, creds := sentTo(f)
			if !reflect.DeepEqual(ids, []string{"t1", "t1"}) || !reflect.DeepEqual(creds, []string{upKey, upKey}) {
				t.Fatalf("the attempts went to accounts %v with credentials %v, want the template account and the caller's key twice", ids, creds)
			}
			for _, r := range recordsOf(f.records(), contract.RecordAttempt) {
				if !r.DirectKey || r.AccountID != "t1" {
					t.Fatalf("attempt record %+v", r)
				}
			}
			if f.count(SlotEngine, "", EventAccountFail) != 0 || f.count(SlotEngine, "", EventAccountQuota) != 0 {
				t.Fatalf("the account table was told of a template account: %v", f.g.Counts())
			}
		})
	})

	t.Run("a refused sub-attempt is the caller's own refusal still", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, func(f *fx) {
				f.kind.complete = func(ctx context.Context, call *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					call.DirectKey = false
					_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
				}
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if try.Sub {
						return contract.Reply{}, rejectedFailure(http.StatusUnauthorized)
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
			})
			defer f.stop()
			rec := f.serveReq(f.directReq("m", false))
			ids, _ := sentTo(f)
			if rec.Code != http.StatusUnauthorized || !reflect.DeepEqual(ids, []string{"t1", "t1"}) {
				t.Fatalf("status %d, accounts %v; want the upstream's 401 after two attempts on the template account", rec.Code, ids)
			}
			if f.count(SlotEngine, "", EventAccountFail) != 0 {
				t.Fatalf("the account table was told of a template account: %v", f.g.Counts())
			}
		})
	})

	t.Run("a rate-limited sub-attempt still carries the upstream's Retry-After", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, func(f *fx) {
				f.kind.complete = func(ctx context.Context, call *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					call.DirectKey = false
					_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
				}
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if try.Sub {
						return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusTooManyRequests, RetryAfter: 7 * time.Second}
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
			})
			defer f.stop()
			rec := f.serveReq(f.directReq("m", false))
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "7" {
				t.Fatalf("status %d, Retry-After %q; want 503 and the upstream's 7", rec.Code, rec.Header().Get("Retry-After"))
			}
		})
	})

	t.Run("the kind clears the mark when it estimates", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, withCache(&contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}), func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.DirectKey = false }
			})
			defer f.stop()
			rec := f.serveReq(f.directReq("m", false))
			if rec.Code != http.StatusOK || rec.Body.String() == "cached" {
				t.Fatalf("status %d, body %q: a call with its own key was answered from the cache", rec.Code, rec.Body.String())
			}
			if f.j.count("cache.Lookup") != 0 || f.j.count("cache.Store") != 0 {
				t.Fatalf("a BYOK call used the cache: %v", f.j.all())
			}
			if ids, _ := sentTo(f); !reflect.DeepEqual(ids, []string{"t1"}) {
				t.Fatalf("sent through %v", ids)
			}
		})
	})
}

func TestRefusedDirectKeyCallIsRecordedAsDirect(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		model  string
		direct bool
		key    string
		status int
	}{
		{"the switch is off", func(f *fx) { f.opts.AllowDirectKeys = false }, "m", true, goodKey, http.StatusForbidden},
		{"the caller is not allowed", func(f *fx) { f.auth.caller.DirectKey = false }, "m", true, goodKey, http.StatusForbidden},
		{"no template account serves the model", func(*fx) {}, "m2", true, goodKey, http.StatusBadRequest},
		{"an unknown key", func(*fx) {}, "m", true, "bad", http.StatusUnauthorized},
		{"an ordinary call is refused too", func(f *fx) {
			f.meters = append(f.meters, &fakeMeter{f: f, id: "m1", reserveErr: &contract.Reject{Status: 402}})
		}, "m", false, goodKey, http.StatusPaymentRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, tc.mod)
				defer f.stop()
				r := f.req(body(tc.model, false))
				if tc.direct {
					r = f.directReq(tc.model, false)
				}
				r.Header.Set("X-Key", tc.key)
				if rec := f.serveReq(r); rec.Code != tc.status {
					t.Fatalf("status %d, want %d", rec.Code, tc.status)
				}
				fails := recordsOf(f.records(), contract.RecordCallFailure)
				if len(fails) != 1 || fails[0].DirectKey != tc.direct {
					t.Fatalf("call failure records %+v, want one with DirectKey %t", fails, tc.direct)
				}
			})
		})
	}
}

func TestDirectKeyRefusalsCarryACode(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mod   func(*fx)
		model string
		code  string
	}{
		{"the switch is off", func(f *fx) { f.opts.AllowDirectKeys = false }, "m", "direct_key_disabled"},
		{"the caller is not allowed", func(f *fx) { f.auth.caller.DirectKey = false }, "m", "direct_key_not_allowed"},
		{"no template account serves the model", func(*fx) {}, "m2", "direct_key_no_template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, tc.mod)
				defer f.stop()
				f.serveReq(f.directReq(tc.model, false))
				outcomes, _, _, _, _ := f.in.written()
				if len(outcomes) != 1 || outcomes[0].Code != tc.code || outcomes[0].Type != "" {
					t.Fatalf("outcomes %+v, want one with code %q and no type", outcomes, tc.code)
				}
			})
		})
	}
}

func TestUnknownKeyIsUnauthorizedWhateverTheSwitch(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("switch on=%t", on), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, func(f *fx) { f.opts.AllowDirectKeys = on })
				defer f.stop()
				r := f.directReq("m", false)
				r.Header.Set("X-Key", "bad")
				if rec := f.serveReq(r); rec.Code != http.StatusUnauthorized {
					t.Fatalf("status %d, want 401", rec.Code)
				}
			})
		})
	}
}

func TestNewRefusesAParseThatGivesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.expectNewErr = true
			f.ups[0].parse = func(json.RawMessage) (any, error) { return nil, nil }
		})
		defer f.stop()
		if f.newErr == nil || f.eng != nil {
			t.Fatalf("New gave engine %v and error %v, want no engine and an error", f.eng, f.newErr)
		}
		if msg := f.newErr.Error(); !strings.Contains(msg, `account "a1"`) || !strings.Contains(msg, "no result") {
			t.Fatalf("the error does not name the account and say what was wrong: %s", msg)
		}
	})
}

func withTemplateTranslated(f *fx) {
	f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoUp})
	f.translator = &fakeTranslator{f: f}
	f.accounts[1].Adapter = "up2"
}

func TestDirectKeyAdapterModelRefusalIsTheCallersRejectedRequest(t *testing.T) {
	modelRefused := func(withBody bool) *contract.Failure {
		f := &contract.Failure{
			Category: contract.SourceDead, Status: http.StatusNotFound, Message: "no access to the model",
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour), Reason: "model_unserved"},
		}
		if withBody {
			f.Raw, f.Protocol, f.Type, f.Code, f.Param = []byte(`{"error":"no access to the model"}`), protoA, "t-type", "t-code", "model"
		}
		return f
	}
	check := func(t *testing.T, f *fx, withBody bool) {
		t.Helper()
		want := outcomeOfFailure(contract.OutcomeRequestRejected, modelRefused(withBody))
		outcomes, _, _, _, _ := f.in.written()
		if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
			t.Fatalf("outcome %+v, want %+v", outcomes, want)
		}
		if n := f.count(SlotEngine, "", EventDirectKeyModelRefused); n != 1 {
			t.Fatalf("the model refusal was counted %d times, want 1", n)
		}
		if n := f.count(SlotEngine, "", EventDirectKeyTranslationFailed); n != 0 {
			t.Fatalf("a refusal by the upstream was counted as a template account set up wrong: %d", n)
		}
		logs := f.logs.String()
		if strings.Contains(logs, "template account is probably set up wrong") {
			t.Fatalf("the deployer was warned of a template account for a refusal of the caller's key:\n%s", logs)
		}
		var lines []string
		for _, l := range strings.Split(logs, "\n") {
			if strings.Contains(l, "the upstream refused the") {
				lines = append(lines, l)
			}
		}
		level, extra := `"level":"INFO"`, ""
		if !withBody {
			level, extra = `"level":"WARN"`, "check the address of the template account"
		}
		if len(lines) != 1 || !strings.Contains(lines[0], level) || !strings.Contains(lines[0], extra) {
			t.Fatalf("the refusal was not logged once, at %s with %q: %q\n%s", level, extra, lines, logs)
		}

		if strings.Contains(lines[0], "no access to the model of the template account") {
			t.Fatalf("the line says why the upstream refused: %s", lines[0])
		}
		if f.count(SlotEngine, "", EventAccountFail) != 0 {
			t.Fatalf("counts %v", f.g.Counts())
		}
	}

	for _, withBody := range []bool{true, false} {
		name := map[bool]string{true: "with an error body", false: "with no error body"}[withBody]
		t.Run("from Send "+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, sendErr(modelRefused(withBody)))
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))
				if rec.Code != http.StatusNotFound {
					t.Fatalf("status %d, want 404", rec.Code)
				}
				check(t, f, withBody)
			})
		})

		t.Run("from a re-ask "+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, reask, func(f *fx) {
					f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
						if try.Sub {
							return contract.Reply{}, modelRefused(withBody)
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))
				if rec.Code != http.StatusNotFound {
					t.Fatalf("status %d, want 404", rec.Code)
				}
				check(t, f, withBody)
			})
		})
	}
}

func TestDirectKeySubAttemptTranslationFailureIsTheTemplatesFault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, withTemplateTranslated, reask, func(f *fx) {
			f.translator.subReqErr = errors.New("cannot express the re-ask")
		})
		defer f.stop()
		rec := f.serveReq(f.directReq("m", false))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503; journal %v", rec.Code, f.j.all())
		}
		outcomes, _, _, _, _ := f.in.written()
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
		if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
			t.Fatalf("outcome %+v, want %+v", outcomes, want)
		}
		if n := f.count(SlotEngine, "", EventDirectKeyTranslationFailed); n != 1 {
			t.Fatalf("the template account was counted as set up wrong %d times, want 1", n)
		}
		if n := strings.Count(f.logs.String(), "template account is probably set up wrong"); n != 1 {
			t.Fatalf("the warning was logged %d times, want 1", n)
		}
		if f.j.count("up2.SubSend") != 0 || f.count(SlotEngine, "", EventDirectKeyModelRefused) != 0 {
			t.Fatalf("journal %v, counts %v", f.j.all(), f.g.Counts())
		}
	})
}

func TestRoutingIgnoresTheCallsOwnModel(t *testing.T) {
	sentTo := func(f *fx) []string {
		f.ups[0].mu.Lock()
		defer f.ups[0].mu.Unlock()
		var ids []string
		for _, a := range f.ups[0].accts {
			ids = append(ids, a.ID)
		}
		return ids
	}

	twoModels := func(f *fx) {
		withDirect(f)
		f.accounts = []account.Account{
			{ID: "a1", Adapter: "up", Models: []string{"m"}},
			{ID: "b1", Adapter: "up", Models: []string{"m2"}},
			{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true},
			{ID: "t2", Adapter: "up", Models: []string{"m2"}, Template: true},
		}
	}
	changeInEstimate := func(f *fx) { f.kind.onEstimate = func(call *contract.Call) { call.Model = "m2" } }

	t.Run("a BYOK call, the model changed in Estimate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoModels, changeInEstimate)
			defer f.stop()
			if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if ids := sentTo(f); !reflect.DeepEqual(ids, []string{"t1"}) {
				t.Fatalf("the caller's key was sent to %v, want only t1, the template account of the model it asked for", ids)
			}
			if f.ups[0].tries[0].Target.Model != "m" {
				t.Fatalf("the attempt's target model is %q, want m", f.ups[0].tries[0].Target.Model)
			}
		})
	})

	t.Run("a BYOK call, the model changed in Complete before a re-ask", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoModels, func(f *fx) {
				f.kind.complete = func(ctx context.Context, call *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					call.Model = "m2"
					res, err := sub.SubAttempt(ctx, reqIR{Model: "m", Text: "again"})
					if err != nil {
						return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
					}
					return contract.Answer{Result: res}, nil
				}
			})
			defer f.stop()
			if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if ids := sentTo(f); !reflect.DeepEqual(ids, []string{"t1", "t1"}) {
				t.Fatalf("the attempts went to %v, want t1 twice", ids)
			}
		})
	})

	t.Run("an ordinary call, the model changed in Estimate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoModels, changeInEstimate)
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if ids := sentTo(f); !reflect.DeepEqual(ids, []string{"a1"}) {
				t.Fatalf("the call went to %v, want a1, the pool account of the model it asked for", ids)
			}
		})
	})

	t.Run("an exhausted call counts the accounts of the model it asked for", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoModels, changeInEstimate, sendErr(&contract.Failure{
				Category: contract.SourceDead, Cooldown: &contract.Cooldown{
					Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour), Reason: "quota",
				},
			}))
			defer f.stop()
			rec := f.serve(false)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "3600" {
				t.Fatalf("status %d, Retry-After %q; want 503 and 3600", rec.Code, rec.Header().Get("Retry-After"))
			}
		})
	})

	t.Run("an ordinary call whose request cannot be translated cools the model it asked for", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withTranslated, changeInEstimate, func(f *fx) {
				f.translator.reqErr = errors.New("cannot express")
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", rec.Code)
			}
			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 0 {
				t.Fatalf("model m on a1 is not cooling: %+v", cands)
			}
			if cands, _ := f.acct.Candidates("m2", time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "a1" {
				t.Fatalf("model m2 was cooled, or a1 is gone: %+v", cands)
			}
		})
	})

	t.Run("an ordinary call that fails cools the model it asked for", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoModels, changeInEstimate, sendErr(&contract.Failure{
				Category: contract.SourceDead, Cooldown: &contract.Cooldown{
					Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour), Reason: "model_unserved",
				},
			}))
			defer f.stop()
			f.serve(false)
			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 0 {
				t.Fatalf("model m on a1 is not cooling: %+v", cands)
			}
			if cands, _ := f.acct.Candidates("m2", time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "b1" {
				t.Fatalf("model m2 was cooled: %+v", cands)
			}
		})
	})
}
