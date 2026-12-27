package hook

import (
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const EventFlushFailed = "flush_failed"

var errRewritePanicked = errors.New("hook: a reply rewrite panicked; the reply is broken")

func (g *Guard) WrapReply(scope *CallScope, parts []Part[contract.ReplyRewriter], call *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	type flush struct {
		site Site
		done func()
	}
	var dones []flush
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		site := Site{Method: RewriteReplyWrap, PluginID: p.PluginID}
		var (
			wrapped http.ResponseWriter
			done    func()
		)
		err := g.Invoke(site, func() error {
			wrapped, done = p.Impl.WrapReply(scope.Ctx(), call, w)
			if wrapped == nil {
				return errors.New("the rewrite's WrapReply returned no writer")
			}
			return nil
		})
		if v := g.Read(site, scope.Stop(), err); v.Kind != VerdictOK {
			continue
		}
		w = &replyGuard{g: g, scope: scope, site: site, inner: wrapped}
		if done != nil {
			dones = append(dones, flush{site, done})
		}
	}
	if len(dones) == 0 {
		return w, nil
	}
	return w, func() {
		for i := len(dones) - 1; i >= 0; i-- {
			if scope.rewritePanicked.Load() {
				return
			}
			f := dones[i]
			if err := g.Invoke(f.site, func() error { f.done(); return nil }); err != nil {
				scope.rewritePanicked.Store(true)
				g.log.Error("reply rewrite panicked while flushing; the call ends as an internal error",
					"plugin", f.site.PluginID, "err", err)
			}
		}
	}
}

type replyGuard struct {
	g     *Guard
	scope *CallScope
	site  Site
	inner http.ResponseWriter

	flushFailed atomic.Bool
}

func (r *replyGuard) call(f func()) (ok bool) {
	if r.scope.rewritePanicked.Load() {
		return false
	}
	if err := r.g.Invoke(r.site, func() error { f(); return nil }); err != nil {
		r.scope.rewritePanicked.Store(true)
		r.g.log.Error("reply rewrite's writer panicked; the call ends as an internal error",
			"plugin", r.site.PluginID, "err", err)
		return false
	}
	return true
}

func (r *replyGuard) Header() http.Header {
	var h http.Header
	if !r.call(func() { h = r.inner.Header() }) || h == nil {
		return http.Header{}
	}
	return h
}

func (r *replyGuard) Write(p []byte) (int, error) {
	var (
		n   int
		err error
	)
	if !r.call(func() { n, err = r.inner.Write(p) }) {
		return 0, errRewritePanicked
	}
	return n, err //nolint:wrapcheck
}

func (r *replyGuard) WriteHeader(status int) {
	r.call(func() { r.inner.WriteHeader(status) })
}

func (r *replyGuard) Flush() {
	var err error
	if !r.call(func() { err = http.NewResponseController(r.inner).Flush() }) || err == nil {
		return
	}
	if !errors.Is(err, http.ErrNotSupported) {
		r.scope.rewriteFlushFailures.Add(1)
	}
	if r.flushFailed.Swap(true) {
		return
	}
	r.g.Count(r.site.key(EventFlushFailed))
	r.g.log.Warn("reply rewrite's writer cannot flush; a stream behind it is held back",
		"plugin", r.site.PluginID, "err", err)
}
