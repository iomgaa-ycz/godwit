package engine

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestIdentityResponseHeaders(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, expose := range []bool{false, true} {
			for _, all := range []bool{false, true} {
				t.Run(fmt.Sprintf("stream=%t/expose=%t/all=%t", stream, expose, all), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						forged := http.Header{"x-godwit-call-id": {"forged"}, "X-Godwit-Policy": {"forged"}, "X-Godwit-Model": {"forged"}, "X-Godwit-Upstream-Model": {"forged"}, "X-Godwit-Account": {"forged"}, "X-Godwit-Outcome": {"forged"}, "x-godwit-evil-request-id": {"forged"}, "X-Request-Id": {"legitimate"}}
						f := newFx(t, replyWithHeader(forged), func(f *fx) {
							f.opts.ExposeAccountHeader = expose
							f.opts.ForwardAllHeaders = all
							f.accounts[0].UpstreamNames = map[string]string{"m": "actual"}
						})
						defer f.stop()
						r := f.serve(stream)
						h := r.Result().Header
						wantHeaders(t, h, map[string]string{"X-Godwit-Policy": "standard", "X-Godwit-Model": "m", "X-Godwit-Upstream-Model": "actual", "X-Request-Id": "legitimate"}, "X-Godwit-Outcome", "X-Godwit-Evil-Request-Id")
						if h.Get("X-Godwit-Call-Id") == "" || strings.Contains(fmt.Sprint(h), "forged") {
							t.Fatalf("untrusted identity: %v", h)
						}
						want := ""
						if expose {
							want = "a1"
						}
						if h.Get("X-Godwit-Account") != want {
							t.Fatalf("account %v", h)
						}
					})
				})
			}
		}
	}
}

func TestIdentityWholeErrorsAndEarlyRefusal(t *testing.T) {
	for _, tc := range []struct {
		name            string
		mod             func(*fx)
		kind            string
		attempt, policy bool
	}{
		{"request rejected", sendErr(&contract.Failure{Category: contract.RequestRejected, Status: 400}), "request_rejected", true, true},
		{"invalid result", sendErr(&contract.Failure{Category: contract.ResultInvalid}), "result_invalid", true, true},
		{"exhausted", sendErr(&contract.Failure{Category: contract.SourceDead}), "exhausted", false, true},
		{"internal", func(f *fx) { f.panicAt("up.Send") }, "internal_error", false, true},
		{"deadline", func(f *fx) {
			f.kind.deadline = time.Second
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				<-ctx.Done()
				return contract.Reply{}, ctx.Err()
			}
		}, "deadline_exceeded", false, true},
		{"stalled", func(f *fx) {
			withPolicy("experiment", executionExperiment())(f)
			f.opts.Models = map[string]ModelPolicy{"m": {Policy: "experiment"}}
			sendErr(&contract.Failure{Category: contract.Transient})(f)
		}, "stalled", false, true},
		{"decode refusal", func(f *fx) { f.in.decodeErr = &contract.Reject{Status: 400} }, "refused", false, false},
	} {
		for _, all := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/all=%t", tc.name, all), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, tc.mod, func(f *fx) { f.opts.ExposeAccountHeader = true; f.opts.ForwardAllHeaders = all })
					defer f.stop()
					h := f.serve(false).Result().Header
					if h.Get("X-Godwit-Call-Id") == "" || h.Get("X-Godwit-Outcome") != tc.kind {
						t.Fatal(h)
					}
					if (h.Get("X-Godwit-Policy") != "") != tc.policy {
						t.Fatal(h)
					}
					if tc.attempt {
						wantHeaders(t, h, map[string]string{"X-Godwit-Model": "m", "X-Godwit-Upstream-Model": "m", "X-Godwit-Account": "a1"})
					} else {
						wantHeaders(t, h, nil, "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account")
					}
				})
			})
		}
	}
}

func TestIdentityCacheAndCanceled(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withCache(nil), func(f *fx) { f.opts.ExposeAccountHeader = true })
				defer f.stop()
				first := f.serve(stream).Result().Header
				second := f.serve(stream).Result().Header
				if first.Get("X-Godwit-Call-Id") == second.Get("X-Godwit-Call-Id") || second.Get("X-Godwit-Call-Id") == "" {
					t.Fatal(first, second)
				}
				wantHeaders(t, second, map[string]string{"X-Godwit-Policy": "standard"}, "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account", "X-Godwit-Outcome")
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				r := f.serveReq(f.req(body("m", stream)).WithContext(ctx))
				if len(r.Header()) != 0 || r.Body.Len() != 0 {
					t.Fatal("canceled response", r.Header(), r.Body.String())
				}
			})
		})
	}
}

func TestIdentityKeepaliveUsesHeldAttemptOrCallOnly(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprint(held), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.opts.ExposeAccountHeader = true
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Target.AccountID == "a1" {
							if !held {
								time.Sleep(20 * time.Second)
								return contract.Reply{}, &contract.Failure{Category: contract.SourceDead}
							}
							return contract.Reply{Header: http.Header{"Request-Id": {"held"}}, Stream: timed(ctx, []contract.Event{metadata("hidden"), errEv(fail())}, 0, 20*time.Second)}, nil
						}
						return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
					}
				})
				defer f.stop()
				r := f.serve(true)
				h := r.Result().Header
				if f.count(SlotEngine, "", EventKeepalive) != 1 {
					t.Fatal("keepalive not reached")
				}
				wantHeaders(t, h, map[string]string{"X-Godwit-Policy": "standard"}, "X-Godwit-Outcome")
				if held {
					wantHeaders(t, h, map[string]string{"X-Godwit-Account": "a1", "X-Godwit-Model": "m", "X-Godwit-Upstream-Model": "m", "Request-Id": "held"})
				} else {
					wantHeaders(t, h, nil, "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account")
				}
			})
		})
	}
}

func TestExposeAccountHeaderReloadSnapshotAndBYOK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		swapped := false
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			if !swapped {
				swapped = true
				opts := *f.eng.opts.Load()
				opts.ExposeAccountHeader = true
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, opts)); err != nil {
					t.Fatal(err)
				}
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		if f.serve(false).Result().Header.Get("X-Godwit-Account") != "" {
			t.Fatal("in-flight snapshot changed")
		}
		second := f.serve(false)
		if second.Result().Header.Get("X-Godwit-Account") != "a1" {
			t.Fatal("reload not visible", second.Code, second.Header(), second.Body.String(), f.logs.String())
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, func(f *fx) { f.opts.ExposeAccountHeader = true })
		defer f.stop()
		r := f.directReq("m", false)
		h := f.serveReq(r).Result().Header
		wantHeaders(t, h, map[string]string{"X-Godwit-Model": "m"}, "X-Godwit-Account")
		if strings.Contains(fmt.Sprint(h), upKey) {
			t.Fatal("key leaked")
		}
	})
}

func TestIdentityStreamFailureDoesNotAddOutcomeHeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(content("answer"), errEv(&contract.Failure{Category: contract.Transient, Message: "cut"}))}, nil
			}
		})
		defer f.stop()
		r := f.serve(true)
		if r.Code != 200 || r.Result().Header.Get("X-Godwit-Outcome") != "" || f.j.count("ingress.Fail") != 1 {
			t.Fatal(r.Code, r.Header(), r.Body.String())
		}
	})
}
