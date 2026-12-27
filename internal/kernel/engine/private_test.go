package engine

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestEngineDecidesByItsOwnCopyOfTheCall(t *testing.T) {
	t.Run("protocol: the translator is still looked up by the caller's", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withTranslated, func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.Protocol = protoUp }
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}

			_, snaps, _ := f.ups[1].sent()
			want := "T:" + body("m", false)
			if len(snaps) != 1 || string(snaps[0].Request.Body) != want || snaps[0].Request.Protocol != protoUp {
				t.Fatalf("the upstream was sent %+v, want protocol %s and body %q", snaps, protoUp, want)
			}
		})
	})

	t.Run("body: the request body is the caller's", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.Body = []byte("changed by the kind") }
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			_, snaps, _ := f.ups[0].sent()
			if len(snaps) != 1 || string(snaps[0].Request.Body) != body("m", false) || snaps[0].Request.Protocol != protoIn {
				t.Fatalf("the upstream was sent %+v, want protocol %s and body %q", snaps, protoIn, body("m", false))
			}
		})
	})

	t.Run("ir: the IR is the decoded one", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.IR = reqIR{Model: "changed by the kind"} }
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			_, snaps, _ := f.ups[0].sent()
			want := reqIR{Model: "m"}
			if len(snaps) != 1 {
				t.Fatalf("%d requests sent, want 1", len(snaps))
			}
			if snaps[0].Request.IR != want {
				t.Fatalf("the upstream was sent the IR %+v, want %+v", snaps[0].Request.IR, want)
			}
		})
	})

	for _, stream := range []bool{false, true} {
		name := map[bool]string{false: "stream: a call that does not stream", true: "stream: a call that streams"}[stream]
		t.Run(name+", checked as such", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.kind.onEstimate = func(call *contract.Call) { call.Stream = !stream }
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						if stream {
							return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				defer f.stop()
				rec := f.serve(stream)
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d: the reply was judged by the stream flag the kind wrote", rec.Code)
				}
				_, _, events, results, started := f.in.written()
				if stream && (started != 1 || len(events) == 0) || !stream && (started != 0 || len(results) != 1) {
					t.Fatalf("written to the caller: %d streams, %d events, %d results", started, len(events), len(results))
				}
			})
		})
	}

	t.Run("stream: a cache replay is judged by the caller's flag", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withCache(defaultResult()), func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.Stream = false }
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
				}
			})
			defer f.stop()
			if rec := f.serve(true); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			_, _, events, results, started := f.in.written()
			if f.j.count("up.Send") != 1 || started != 1 || len(events) == 0 || len(results) != 0 {
				t.Fatalf("up.Send %d, %d streams, %d events, %d results: a whole result was written to a caller that streams\njournal: %v",
					f.j.count("up.Send"), started, len(events), len(results), f.j.all())
			}
		})
	})

	t.Run("stream: a streamed answer is summarized and stored", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withCache(nil), func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) { call.Stream = false }
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
				}
			})
			defer f.stop()
			if rec := f.serve(true); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			want := []*contract.Result{{Raw: []byte("hello"), Usage: use(3, 5)}}
			if f.j.count("kind.Summarize") != 1 || !reflect.DeepEqual(f.cache.stored, want) {
				t.Fatalf("summarized %d times, stored %v, want one summary, stored as a result with the text %q",
					f.j.count("kind.Summarize"), f.cache.stored, "hello")
			}
		})
	})

	for _, bypass := range []bool{true, false} {
		name := map[bool]string{true: "cache bypass: asked for and cleared by the kind", false: "cache bypass: not asked for and set by the kind"}[bypass]
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withCache(nil), func(f *fx) {
					f.kind.onEstimate = func(call *contract.Call) { call.Controls.CacheBypass = !bypass }
				})
				defer f.stop()
				r := f.req(body("m", false))
				if bypass {
					r.Header.Set(contract.HeaderCacheBypass, "true")
				}
				if rec := f.serveReq(r); rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				if used := f.j.count("cache.Lookup")+f.j.count("cache.Store") > 0; used == bypass {
					t.Fatalf("the cache was used: %v, the caller asked to bypass it: %v\njournal: %v", used, bypass, f.j.all())
				}
			})
		})
	}
}
