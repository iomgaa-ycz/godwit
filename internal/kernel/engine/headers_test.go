package engine

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func upHeaders() http.Header {
	return http.Header{
		"X-Request-Id":                   {"req-1"},
		"x-proto-request-id":             {"proto-req-1"},
		"Retry-After":                    {"3"},
		"x-ratelimit-remaining-requests": {"99"},
		"Set-Cookie":                     {"s=1"},
	}
}

func replyWithHeader(h http.Header) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			if call.Stream {
				return contract.Reply{Stream: f.stream(defaultEvents()...), Header: h}, nil
			}
			return contract.Reply{Result: defaultResult(), Header: h}, nil
		}
	}
}

func wantHeaders(t *testing.T, got http.Header, present map[string]string, absent ...string) {
	t.Helper()
	for k, v := range present {
		if vs := got.Values(k); !reflect.DeepEqual(vs, []string{v}) {
			t.Errorf("header %s is %q, want [%q]; all headers %v", k, vs, v, got)
		}
	}
	for _, k := range absent {
		if vs := got.Values(k); len(vs) != 0 {
			t.Errorf("header %s is %q, want it absent; all headers %v", k, vs, got)
		}
	}
}

var (
	defaultHeaders = map[string]string{"X-Request-Id": "req-1", "X-Proto-Request-Id": "proto-req-1", "Retry-After": "3"}
	allHeaders     = map[string]string{
		"X-Request-Id": "req-1", "X-Proto-Request-Id": "proto-req-1", "Retry-After": "3",
		"X-Ratelimit-Remaining-Requests": "99",
	}
)

func TestCallerHeaders(t *testing.T) {
	in := http.Header{
		"X-Request-Id":                   {"a"},
		"request-id":                     {"b"},
		"x-proto-request-id":             {"c"},
		"X-PROTO-REQUEST-ID":             {"d"},
		"Retry-After":                    {"5"},
		"x-ratelimit-remaining-requests": {"99"},
		"X-Trace":                        {"t"},
		"Set-Cookie":                     {"s=1"},
		"Authorization":                  {"Bearer x"},
		"Content-Length":                 {"10"},
		"Connection":                     {"close"},

		"x-api-key-request-id": {"leak"},
		"x-session-token":      {"leak"},
	}
	orig := in.Clone()

	def := callerHeaders(in, false)
	if want := (http.Header{
		"X-Request-Id": {"a"}, "Request-Id": {"b"}, "X-Proto-Request-Id": {"c", "d"}, "Retry-After": {"5"},
	}); !sameHeader(def, want) {
		t.Errorf("default %v, want %v", def, want)
	}

	all := callerHeaders(in, true)
	for _, name := range []string{"Set-Cookie", "Authorization", "Content-Length", "Connection", "X-Api-Key-Request-Id", "X-Session-Token"} {
		if len(all.Values(name)) != 0 {
			t.Errorf("all let %s through: %v", name, all)
		}
	}
	for _, name := range []string{"X-Request-Id", "X-Ratelimit-Remaining-Requests", "X-Trace", "Retry-After"} {
		if len(all.Values(name)) != 1 {
			t.Errorf("all dropped %s: %v", name, all)
		}
	}

	def["X-Request-Id"][0] = "changed"
	if !reflect.DeepEqual(in, orig) {
		t.Errorf("the upstream's headers were changed: %v", in)
	}

	if got := callerHeaders(nil, true); got == nil || len(got) != 0 {
		t.Errorf("no headers gave %#v, want an empty map", got)
	}
}

func sameHeader(a, b http.Header) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv := slices.Clone(b[k])
		av = slices.Clone(av)
		slices.Sort(av)
		slices.Sort(bv)
		if !slices.Equal(av, bv) {
			return false
		}
	}
	return true
}

func TestSuccessHeaders(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, all := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t all=%t", stream, all), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					up := upHeaders()
					f := newFx(t, replyWithHeader(up), func(f *fx) { f.opts.ForwardAllHeaders = all })
					defer f.stop()
					rec := f.serve(stream)
					if rec.Code != http.StatusOK {
						t.Fatalf("status %d", rec.Code)
					}
					got := rec.Result().Header
					if all {
						wantHeaders(t, got, allHeaders, "Set-Cookie")
					} else {
						wantHeaders(t, got, defaultHeaders, "X-Ratelimit-Remaining-Requests", "Set-Cookie")
					}
					if !reflect.DeepEqual(up, upHeaders()) {
						t.Fatalf("the upstream's headers were changed: %v", up)
					}
				})
			})
		}
	}
}

func TestIngressHeadersOverrideTheUpstreams(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, replyWithHeader(upHeaders()), func(f *fx) {
					f.opts.ForwardAllHeaders = true
					f.in.own = map[string]string{"X-Request-Id": "ingress-own", "X-Ratelimit-Remaining-Requests": "7"}
				})
				defer f.stop()
				rec := f.serve(stream)
				wantHeaders(t, rec.Result().Header, map[string]string{
					"X-Request-Id": "ingress-own", "X-Ratelimit-Remaining-Requests": "7",
					"X-Proto-Request-Id": "proto-req-1", "Retry-After": "3",
				}, "Set-Cookie")
			})
		})
	}
}

func TestIngressHeadersOverrideTheUpstreamsOnAnOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			sendErr(&contract.Failure{
				Category: contract.RequestRejected, Status: http.StatusNotFound, Message: "no", Header: upHeaders(),
			})(f)
			f.in.own = map[string]string{"X-Request-Id": "ingress-own"}
		})
		defer f.stop()
		rec := f.serve(false)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status %d", rec.Code)
		}
		wantHeaders(t, rec.Result().Header, map[string]string{
			"X-Request-Id": "ingress-own", "X-Proto-Request-Id": "proto-req-1", "Retry-After": "3",
		}, "Set-Cookie", "X-Ratelimit-Remaining-Requests")
	})
}

func TestRejectedAndInvalidAnswersCarryTheUpstreamsHeaders(t *testing.T) {
	invalidFromComplete := func(f *fx) {
		replyWithHeader(upHeaders())(f)
		f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
			return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid, Message: "unusable"}
		}
	}
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		direct bool
		stream bool
		status int
	}{
		{
			name: "rejected, from Send",
			mod: sendErr(&contract.Failure{
				Category: contract.RequestRejected, Status: http.StatusNotFound, Message: "no", Header: upHeaders(),
			}),
			status: http.StatusNotFound,
		},
		{
			name: "rejected, from the first event of a stream",
			mod: func(f *fx) {
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					fail := &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest, Message: "no"}
					return contract.Reply{Stream: f.stream(errEv(fail)), Header: upHeaders()}, nil
				}
			},
			stream: true, status: http.StatusBadRequest,
		},
		{name: "invalid, from Complete", mod: invalidFromComplete, status: http.StatusUnprocessableEntity},
		{
			name: "invalid, from Send",
			mod: sendErr(&contract.Failure{
				Category: contract.ResultInvalid, Message: "unusable", Header: upHeaders(),
			}),
			status: http.StatusUnprocessableEntity,
		},
		{
			name: "a caller's own key refused",
			mod: func(f *fx) {
				withDirect(f)
				fail := rejectedFailure(http.StatusUnauthorized)
				fail.Header = upHeaders()
				sendErr(fail)(f)
			},
			direct: true, status: http.StatusUnauthorized,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mod)
				defer f.stop()
				r := f.req(body("m", tc.stream))
				if tc.direct {
					r = f.directReq("m", tc.stream)
				}
				rec := f.serveReq(r)
				if rec.Code != tc.status {
					t.Fatalf("status %d, want %d", rec.Code, tc.status)
				}
				wantHeaders(t, rec.Result().Header, defaultHeaders, "X-Ratelimit-Remaining-Requests", "Set-Cookie")
			})
		})
	}
}

func TestOtherOutcomesCarryNoUpstreamHeaders(t *testing.T) {
	withHeader := func(f *contract.Failure) *contract.Failure {
		f.Header = http.Header{
			"X-Request-Id": {"req-1"}, "x-proto-request-id": {"proto-req-1"}, "Retry-After": {"4711"},
		}
		return f
	}
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		status int

		wholeOnly bool
	}{
		{name: "the upstream answers 500", mod: sendErr(withHeader(&contract.Failure{Category: contract.Transient, Status: http.StatusInternalServerError})), status: http.StatusServiceUnavailable},
		{name: "the account is refused", mod: sendErr(withHeader(&contract.Failure{Category: contract.SourceDead, Status: http.StatusUnauthorized})), status: http.StatusServiceUnavailable},
		{name: "the upstream pushes back", mod: sendErr(withHeader(&contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests})), status: http.StatusServiceUnavailable},
		{
			name: "the kind's completion panics after a reply with headers",
			mod: func(f *fx) {
				replyWithHeader(upHeaders())(f)
				f.panicAt("kind.Complete")
			},
			status: http.StatusInternalServerError, wholeOnly: true,
		},
		{
			name: "the kind's completion fails as transient after a reply with headers",
			mod: func(f *fx) {
				replyWithHeader(upHeaders())(f)
				f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
					return contract.Answer{}, &contract.Failure{Category: contract.Transient, Message: "empty"}
				}
			},
			status: http.StatusServiceUnavailable, wholeOnly: true,
		},
	} {
		for _, stream := range []bool{false, true} {
			if stream && tc.wholeOnly {
				continue
			}
			t.Run(fmt.Sprintf("%s stream=%t", tc.name, stream), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, tc.mod, func(f *fx) { f.opts.ForwardAllHeaders = true })
					defer f.stop()
					rec := f.serve(stream)
					if rec.Code != tc.status {
						t.Fatalf("status %d, want %d", rec.Code, tc.status)
					}
					got := rec.Result().Header
					wantHeaders(t, got, nil, "X-Request-Id", "X-Proto-Request-Id", "Set-Cookie")

					outcomes, _, _, _, _ := f.in.written()
					want := ""
					if len(outcomes) == 1 && outcomes[0].RetryAfter > 0 {
						want = strconv.Itoa(int(math.Ceil(outcomes[0].RetryAfter.Seconds())))
					}
					if got.Get("Retry-After") != want || got.Get("Retry-After") == "4711" {
						t.Fatalf("Retry-After %q, want the outcome's %q (outcomes %+v)", got.Get("Retry-After"), want, outcomes)
					}
				})
			})
		}
	}
}

func TestHeadersAreThoseOfTheAttemptThatAnswered(t *testing.T) {
	first := http.Header{"X-Request-Id": {"first"}}
	second := http.Header{"X-Request-Id": {"second"}}
	sub := func(onSub func() (contract.Reply, error)) func(*fx) {
		return func(f *fx) {
			reask(f)
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				if try.Sub {
					return onSub()
				}
				return contract.Reply{Result: defaultResult(), Header: first}, nil
			}
		}
	}
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		status int
		want   string
	}{
		{
			name: "the re-ask answers",
			mod: sub(func() (contract.Reply, error) {
				return contract.Reply{Result: &contract.Result{Raw: []byte("second"), Usage: use(1, 1)}, Header: second}, nil
			}),
			status: http.StatusOK, want: "second",
		},
		{
			name: "the re-ask is rejected, with headers",
			mod: sub(func() (contract.Reply, error) {
				return contract.Reply{}, &contract.Failure{
					Category: contract.RequestRejected, Status: http.StatusBadRequest, Header: http.Header{"X-Request-Id": {"sub-fail"}},
				}
			}),
			status: http.StatusBadRequest, want: "sub-fail",
		},
		{
			name: "the re-ask is rejected, with none",
			mod: sub(func() (contract.Reply, error) {
				return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest}
			}),
			status: http.StatusBadRequest, want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mod)
				defer f.stop()
				rec := f.serve(false)
				if rec.Code != tc.status {
					t.Fatalf("status %d, want %d", rec.Code, tc.status)
				}
				if got := rec.Result().Header.Values("X-Request-Id"); tc.want == "" && len(got) != 0 || tc.want != "" && !reflect.DeepEqual(got, []string{tc.want}) {
					t.Fatalf("X-Request-Id %q, want %q", got, tc.want)
				}
			})
		})
	}
}

func TestCacheReplayCarriesNoUpstreamHeaders(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, all := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t all=%t", stream, all), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, withCache(nil), replyWithHeader(upHeaders()), func(f *fx) { f.opts.ForwardAllHeaders = all })
					defer f.stop()
					first := f.serve(stream)
					wantHeaders(t, first.Result().Header, map[string]string{"X-Request-Id": "req-1"})
					second := f.serve(stream)
					if second.Code != http.StatusOK || f.j.count("up.Send") != 1 || f.j.count("kind.Replay") != 1 {
						t.Fatalf("the second call was not the cache's: status %d, journal %v", second.Code, f.j.all())
					}
					wantHeaders(t, second.Result().Header, nil, "X-Request-Id", "X-Proto-Request-Id", "Retry-After", "X-Ratelimit-Remaining-Requests", "Set-Cookie")
				})
			})
		}
	}
}

type ownHeaderWriter struct {
	inner http.ResponseWriter
	h     http.Header
	hide  []string
}

func (w *ownHeaderWriter) Header() http.Header { return w.h }
func (w *ownHeaderWriter) Write(p []byte) (int, error) {
	n, err := w.inner.Write(p)
	if err != nil {
		return n, fmt.Errorf("lower layer: %w", err)
	}
	return n, nil
}

func (w *ownHeaderWriter) Flush() { _ = http.NewResponseController(w.inner).Flush() }

func (w *ownHeaderWriter) WriteHeader(code int) {
	for k, vs := range w.h {
		if !slices.Contains(w.hide, k) {
			w.inner.Header()[k] = vs
		}
	}
	w.inner.WriteHeader(code)
}

func TestUpstreamHeadersGoThroughTheReplyRewrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hide    []string
		present map[string]string
		absent  []string
	}{
		{
			name:    "a rewrite that passes every header down",
			present: map[string]string{"X-Request-Id": "ingress-own", "X-Proto-Request-Id": "proto-req-1", "Retry-After": "3"},
			absent:  []string{"X-Ratelimit-Remaining-Requests", "Set-Cookie"},
		},
		{
			name:    "a rewrite that holds back the request ID",
			hide:    []string{"X-Proto-Request-Id"},
			present: map[string]string{"X-Request-Id": "ingress-own", "Retry-After": "3"},
			absent:  []string{"X-Proto-Request-Id", "Set-Cookie"},
		},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%t", tc.name, stream), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, replyWithHeader(upHeaders()), func(f *fx) {
						f.in.own = map[string]string{"X-Request-Id": "ingress-own"}
						f.transforms = append(f.transforms, &fakeTransform{
							f: f, id: "rw", reply: true,
							wrapReply: func(w http.ResponseWriter) (http.ResponseWriter, func()) {
								return &ownHeaderWriter{inner: w, h: http.Header{}, hide: tc.hide}, nil
							},
						})
					})
					defer f.stop()
					rec := f.serve(stream)
					if rec.Code != http.StatusOK {
						t.Fatalf("status %d", rec.Code)
					}
					wantHeaders(t, rec.Result().Header, tc.present, tc.absent...)
				})
			})
		}
	}
}
