package hook

import (
	"context"
	"errors"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type CacheSession struct {
	g     *Guard
	scope *CallScope
	call  *contract.Call

	stream bool
	kind   Part[contract.CacheableKind]
	cache  Part[contract.Cache]
	on     bool

	key    string
	looked bool
}

type CacheCall struct {
	Stream bool

	Bypass bool
}

func (g *Guard) NewCacheSession(scope *CallScope, kind Part[contract.Kind], cache *Part[contract.Cache], call *contract.Call, own CacheCall) *CacheSession {
	c := &CacheSession{g: g, scope: scope, call: call, stream: own.Stream}
	ck, cacheable := kind.Impl.(contract.CacheableKind)
	if cache == nil || !cacheable || own.Bypass {
		return c
	}
	c.on = true
	c.kind = Part[contract.CacheableKind]{PluginID: kind.PluginID, Impl: ck}
	c.cache = *cache
	return c
}

var errReplayShape = errors.New("replay is not the form the call wants")

func (c *CacheSession) Lookup() (reply contract.Reply, cached *contract.Result, hit bool) {
	if !c.on {
		return contract.Reply{}, nil, false
	}
	keySite := Site{Method: KindCacheKey, PluginID: c.kind.PluginID}
	var key string
	err := c.g.Invoke(keySite, func() (e error) {
		key, e = c.kind.Impl.CacheKey(c.scope.Ctx(), c.call)
		return keySite.wrap(e)
	})
	if c.g.Read(keySite, c.scope.Stop(), err).Kind != VerdictOK {
		return contract.Reply{}, nil, false
	}
	c.key, c.looked = key, true

	lookSite := Site{Method: CacheLookup, PluginID: c.cache.PluginID}
	err = c.g.Invoke(lookSite, func() (e error) {
		cached, e = c.cache.Impl.Lookup(c.scope.Ctx(), c.call, key)
		return lookSite.wrap(e)
	})
	if c.g.Read(lookSite, c.scope.Stop(), err).Kind != VerdictOK || cached == nil {
		return contract.Reply{}, nil, false
	}

	replaySite := Site{Method: KindReplay, PluginID: c.kind.PluginID}
	err = c.g.Invoke(replaySite, func() (e error) {
		reply, e = c.kind.Impl.Replay(c.scope.Ctx(), c.call, cached)
		if e == nil && (c.stream && reply.Stream == nil || !c.stream && reply.Result == nil) {
			e = errReplayShape
		}
		return e
	})
	if c.g.Read(replaySite, c.scope.Stop(), err).Kind != VerdictOK {
		return contract.Reply{}, nil, false
	}
	if reply.Stream != nil {
		reply.Stream = contract.CheckStream(reply.Stream)
	}
	return reply, cached, true
}

func (c *CacheSession) NextReplayed(s contract.EventStream, landed bool) (contract.Event, Verdict) {
	site := Site{Method: KindReplay, PluginID: c.kind.PluginID}
	var ev contract.Event
	err := c.g.Invoke(site, func() (e error) {
		ev, e = s.Next()
		return site.wrap(e)
	})
	if err == nil && ev.Class == contract.EventError {
		err = ev.Err
	}
	if err == nil {
		return ev, Verdict{Kind: VerdictOK}
	}
	if stop := c.scope.Stop(); !landed || stop.Call != "" {
		return ev, c.g.Read(site, stop, err)
	}
	return ev, c.g.internal(site, "replayed stream failed after it landed", err)
}

func (c *CacheSession) CloseReplayed(s contract.EventStream) {
	site := Site{Method: KindReplayClose, PluginID: c.kind.PluginID}
	c.g.Read(site, Stop{}, c.g.Invoke(site, s.Close))
}

var errNoSummary = errors.New("the kind's Summarize gave no result")

func (c *CacheSession) Store(ans contract.Answer) {
	if !c.looked {
		return
	}
	call := func(m Method, id string, f func(context.Context) error) bool {
		ctx, cancel := c.scope.AfterHandOverContext()
		defer cancel()
		site := Site{Method: m, PluginID: id}
		return c.g.Read(site, Stop{}, c.g.Invoke(site, func() error { return f(ctx) })).Kind == VerdictOK
	}
	var ok bool
	if !call(KindStorable, c.kind.PluginID, func(ctx context.Context) (e error) {
		ok, e = c.kind.Impl.Storable(ctx, c.call, ans)
		return Site{Method: KindStorable, PluginID: c.kind.PluginID}.wrap(e)
	}) || !ok {
		return
	}
	res := ans.Result
	if c.stream && !call(KindSummarize, c.kind.PluginID, func(ctx context.Context) (e error) {
		if res, e = c.kind.Impl.Summarize(ctx, c.call, ans.Events); e == nil && res == nil {
			e = errNoSummary
		}
		return e
	}) {
		return
	}
	call(CacheStore, c.cache.PluginID, func(ctx context.Context) error {
		return c.cache.Impl.Store(ctx, c.call, c.key, res)
	})
}
