package hook

import (
	"context"
	"net/http"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func Do[T any](g *Guard, s Site, f func() (T, error)) (T, error) {
	var v T
	err := g.Invoke(s, func() (e error) {
		v, e = f()
		return s.wrap(e)
	})
	return v, err
}

func (g *Guard) Filter(kindID string, f contract.EventFilter) contract.EventFilter {
	if f == nil {
		return nil
	}
	site := Site{Method: KindFilter, PluginID: kindID}
	return func(ev contract.Event) ([]contract.Event, error) {
		var out []contract.Event
		err := g.Invoke(site, func() (e error) {
			out, e = f(ev)
			return e
		})
		return out, err
	}
}

type Stream struct {
	g        *Guard
	adapter  string
	s        contract.EventStream
	quotaErr error
}

func (g *Guard) Stream(adapter string, s contract.EventStream) *Stream {
	return &Stream{g: g, adapter: adapter, s: contract.CheckStream(s)}
}

func (st *Stream) site(m Method) Site { return Site{Method: m, PluginID: st.adapter} }

func (st *Stream) Next() (contract.Event, error) {
	var ev contract.Event
	err := st.g.Invoke(st.site(StreamNext), func() (e error) {
		ev, e = st.s.Next()
		return e //nolint:wrapcheck
	})
	return ev, err
}

func (st *Stream) Close() error {
	return st.g.Invoke(st.site(StreamClose), st.s.Close)
}

func (st *Stream) Quota() *contract.QuotaSignal {
	var q *contract.QuotaSignal
	st.quotaErr = st.g.Invoke(st.site(StreamQuota), func() error {
		q = st.s.Quota()
		return nil
	})
	return q
}

func (st *Stream) QuotaErr() error { return st.quotaErr }

func (g *Guard) ResponseTranslator(translatorID string, rt contract.ResponseTranslator) contract.ResponseTranslator {
	if rt == nil {
		return nil
	}
	return &guardedTranslator{g: g, site: Site{Method: TranslateResponse, PluginID: translatorID}, rt: rt}
}

type guardedTranslator struct {
	g    *Guard
	site Site
	rt   contract.ResponseTranslator
}

func (t *guardedTranslator) Event(ctx context.Context, ev contract.Event) ([]contract.Event, error) {
	return Do(t.g, t.site, func() ([]contract.Event, error) { return t.rt.Event(ctx, ev) })
}

func (t *guardedTranslator) Result(ctx context.Context, res *contract.Result) (*contract.Result, error) {
	return Do(t.g, t.site, func() (*contract.Result, error) { return t.rt.Result(ctx, res) })
}

func (g *Guard) Handler(pluginID string, h http.Handler) http.Handler {
	site := Site{Method: APIServe, PluginID: pluginID}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := g.Invoke(site, func() error { h.ServeHTTP(w, r); return nil }); err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}
	})
}

func (g *Guard) ReleaseThinking(up Part[contract.Upstream], account contract.UpstreamAccount, model string) bool {
	impl, ok := up.Impl.(contract.ThinkingReleaser)
	if !ok {
		return false
	}
	site := Site{Method: UpstreamThinking, PluginID: up.PluginID}
	allow, err := Do(g, site, func() (bool, error) { return impl.ReleaseThinking(account, model) })
	return g.Read(site, Stop{}, err).Kind == VerdictOK && allow
}

func (g *Guard) Prefill(up Part[contract.Upstream], account contract.UpstreamAccount, model string) (bool, Verdict) {
	site := Site{Method: UpstreamPrefill, PluginID: up.PluginID}
	allow, err := Do(g, site, func() (bool, error) { return up.Impl.Prefill(account, model), nil })
	v := g.Read(site, Stop{}, err)
	return v.Kind == VerdictOK && allow, v
}
