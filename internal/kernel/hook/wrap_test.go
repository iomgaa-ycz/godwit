package hook_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type boom struct{}

var (
	_ contract.StreamIngress      = boom{}
	_ contract.StreamIngress      = boomStreamIngress{}
	_ contract.StreamWriter       = boomStream{}
	_ contract.ContinuableKind    = boom{}
	_ contract.Upstream           = boom{}
	_ contract.EventStream        = boom{}
	_ contract.Translator         = boom{}
	_ contract.ResponseTranslator = boom{}
	_ contract.Sink               = boom{}
	_ contract.Store              = boom{}
)

type boomStreamIngress struct{ boom }

func (boomStreamIngress) OpenStream(context.Context, http.ResponseWriter, *contract.Call) (contract.StreamWriter, error) {
	return boomStream{}, nil
}

type boomStream struct{}

func (boomStream) Event(context.Context, contract.Event) error  { panic("Event") }
func (boomStream) KeepAlive(context.Context) error              { panic("KeepAlive") }
func (boomStream) Fail(context.Context, contract.Outcome) error { panic("Fail") }
func (boomStream) Close()                                       { panic("Close") }

func (boom) Protocol() string { panic("Protocol") }
func (boom) Receive(context.Context, *http.Request) (contract.Envelope, error) {
	panic("Receive")
}

func (boom) Decode(context.Context, *contract.Envelope, []byte) (contract.Decoded, error) {
	panic("Decode")
}
func (boom) Encode(context.Context, *contract.Call, any) ([]byte, error) { panic("Encode") }
func (boom) WriteResult(context.Context, http.ResponseWriter, *contract.Call, *contract.Result) error {
	panic("WriteResult")
}

func (boom) OpenStream(context.Context, http.ResponseWriter, *contract.Call) (contract.StreamWriter, error) {
	panic("OpenStream")
}

func (boom) WriteOutcome(context.Context, http.ResponseWriter, contract.Outcome) error {
	panic("WriteOutcome")
}

func (boom) Capabilities() contract.Capabilities                              { panic("Capabilities") }
func (boom) Measures() []contract.Measure                                     { panic("Measures") }
func (boom) Defaults() contract.GovernanceDefaults                            { panic("Defaults") }
func (boom) Estimate(context.Context, *contract.Call) (contract.Usage, error) { panic("Estimate") }
func (boom) Complete(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
	panic("Complete")
}

func (boom) Continue(context.Context, *contract.Call, []contract.Event) (any, contract.EventFilter, error) {
	panic("Continue")
}
func (boom) Prefill(contract.UpstreamAccount, string) bool { panic("Prefill") }
func (boom) ParseAccount(json.RawMessage) (any, error)     { panic("ParseAccount") }
func (boom) Send(context.Context, *contract.Call, *contract.Attempt, contract.UpstreamAccount) (contract.Reply, error) {
	panic("Send")
}
func (boom) Next() (contract.Event, error) { panic("Next") }
func (boom) Close() error                  { panic("Close") }
func (boom) Quota() *contract.QuotaSignal  { panic("Quota") }
func (boom) Request(context.Context, *contract.Call, *contract.Attempt, []byte) ([]byte, error) {
	panic("Request")
}

func (boom) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	panic("Response")
}

func (boom) Event(context.Context, contract.Event) ([]contract.Event, error) {
	panic("Event")
}

func (boom) Result(context.Context, *contract.Result) (*contract.Result, error) {
	panic("Result")
}
func (boom) Write(context.Context, []contract.Record) error { panic("Write") }
func (boom) Load(context.Context) (contract.State, error)   { panic("Load") }
func (boom) Save(context.Context, contract.State) error     { panic("Save") }
func (boom) ServeHTTP(http.ResponseWriter, *http.Request)   { panic("ServeHTTP") }
func pass[T any](v func() T) func() (T, error)              { return func() (T, error) { return v(), nil } }

func site(m hook.Method) hook.Site { return hook.Site{Method: m, PluginID: "p"} }

type caseCall struct {
	method hook.Method
	call   func(*hook.Guard) error
}

func guarded(err error) error { return fmt.Errorf("guarded: %w", err) }

func doing[T any](m hook.Method, f func() (T, error)) caseCall {
	return caseCall{m, func(g *hook.Guard) error { _, err := hook.Do(g, site(m), f); return guarded(err) }}
}

func secondEventPanics() contract.EventFilter {
	n := 0
	return func(ev contract.Event) ([]contract.Event, error) {
		if n++; n == 2 {
			panic("filter")
		}
		return []contract.Event{ev}, nil
	}
}

func TestGuardEveryPluginCall(t *testing.T) {
	ctx := t.Context()
	var b boom
	cases := []caseCall{
		doing(hook.IngressOther, pass(b.Protocol)),
		doing(hook.IngressReceive, func() (contract.Envelope, error) { return b.Receive(ctx, nil) }),
		doing(hook.IngressDecode, func() (contract.Decoded, error) { return b.Decode(ctx, nil, nil) }),
		doing(hook.IngressEncode, func() ([]byte, error) { return b.Encode(ctx, nil, nil) }),
		doing(hook.KindCall, pass(b.Capabilities)),
		doing(hook.KindCall, pass(b.Measures)),
		doing(hook.KindCall, pass(b.Defaults)),
		doing(hook.KindCall, func() (contract.Usage, error) { return b.Estimate(ctx, nil) }),
		doing(hook.KindComplete, func() (contract.Answer, error) { return b.Complete(ctx, nil, contract.Answer{}, nil) }),
		doing(hook.KindCall, func() (contract.EventFilter, error) { _, f, err := b.Continue(ctx, nil, nil); return f, err }),
		doing(hook.UpstreamOther, pass(b.Protocol)),
		doing(hook.UpstreamOther, func() (bool, error) { return b.Prefill(contract.UpstreamAccount{}, "m"), nil }),

		doing(hook.UpstreamOther, func() (any, error) { return b.ParseAccount(nil) }),
		doing(hook.UpstreamSend, func() (contract.Reply, error) { return b.Send(ctx, nil, nil, contract.UpstreamAccount{}) }),
		doing(hook.TranslateRequest, func() ([]byte, error) { return b.Request(ctx, nil, nil, nil) }),
		doing(hook.TranslateResponse, func() (contract.ResponseTranslator, error) { return b.Response(ctx, nil, nil) }),
		{hook.SinkWrite, func(g *hook.Guard) error {
			return g.Invoke(site(hook.SinkWrite), func() error { return b.Write(ctx, nil) })
		}},
		doing(hook.StoreLoad, func() (contract.State, error) { return b.Load(ctx) }),
		{hook.StoreSave, func(g *hook.Guard) error {
			return g.Invoke(site(hook.StoreSave), func() error { return b.Save(ctx, contract.State{}) })
		}},
		{hook.StreamNext, func(g *hook.Guard) error { _, err := g.Stream("p", b).Next(); return guarded(err) }},
		{hook.StreamClose, func(g *hook.Guard) error { return g.Stream("p", b).Close() }},
		{hook.StreamQuota, func(g *hook.Guard) error {
			s := g.Stream("p", b)
			if q := s.Quota(); q != nil {
				t.Errorf("Quota after a panic = %v, want nil", q)
			}
			return s.QuotaErr()
		}},
		{hook.TranslateResponse, func(g *hook.Guard) error {
			_, err := g.ResponseTranslator("p", b).Event(ctx, contract.Event{})
			return guarded(err)
		}},
		{hook.TranslateResponse, func(g *hook.Guard) error {
			_, err := g.ResponseTranslator("p", b).Result(ctx, &contract.Result{})
			return guarded(err)
		}},
		{hook.KindFilter, func(g *hook.Guard) error {
			f := g.Filter("p", secondEventPanics())
			if out, err := f(contract.Event{Class: contract.EventContent}); err != nil || len(out) != 1 {
				t.Errorf("first event: %v, %v; want it passed", out, err)
			}
			_, err := f(contract.Event{Class: contract.EventContent})
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.method.String(), func(t *testing.T) {
			g, lb := newGuard()
			err := c.call(g)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("err = %v, want an *InternalError", err)
			}
			slot := c.method.Slot()
			if !strings.Contains(ie.Message, slot) || !strings.Contains(ie.Message, `"p"`) {
				t.Errorf("Message %q does not name slot %q and plugin p", ie.Message, slot)
			}
			key := hook.Key{Slot: slot, PluginID: "p", Event: hook.EventPanic}
			if got := g.Counts(); len(got) != 1 || got[key] != 1 {
				t.Errorf("counts = %v, want {%v: 1}", got, key)
			}
			if !strings.Contains(lb.String(), "runtime/debug.Stack") {
				t.Errorf("log has no stack: %s", lb.String())
			}
		})
	}
}

func TestGuardHandler(t *testing.T) {
	g, lb := newGuard()
	rec := httptest.NewRecorder()
	g.Handler("p", boom{}).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", rec.Code)
	}
	key := hook.Key{Slot: hook.SlotAPI, PluginID: "p", Event: hook.EventPanic}
	if got := g.Counts(); len(got) != 1 || got[key] != 1 {
		t.Errorf("counts = %v, want {%v: 1}", got, key)
	}
	if !strings.Contains(lb.String(), "runtime/debug.Stack") {
		t.Errorf("log has no stack: %s", lb.String())
	}
	ok := httptest.NewRecorder()
	g.Handler("q", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })).
		ServeHTTP(ok, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin", nil))
	if ok.Code != http.StatusTeapot {
		t.Errorf("a handler that does not panic answered %d, want its own 418", ok.Code)
	}
}
