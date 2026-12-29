package pluginrt

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type slot string

const (
	slotKind       slot = "kind"
	slotUpstream   slot = "upstream"
	slotStrategy   slot = "strategy"
	slotPolicy     slot = "policy"
	slotIngress    slot = "ingress"
	slotAPI        slot = "api"
	slotTranslator slot = "translator"
	slotCache      slot = "cache"
	slotStore      slot = "store"
	slotAuth       slot = "auth"
	slotTransform  slot = "transform"
	slotMeter      slot = "meter"
	slotObserver   slot = "observer"
	slotSink       slot = "sink"
)

type partKey struct {
	slot slot
	key  string
}

type part struct {
	key         partKey
	route       contract.Route
	pair        [2]string
	protocol    string
	impl        any
	owner       *instance
	republished bool
	removed     bool
}

type service struct {
	v  any
	by *instance
}

type builder struct {
	mu       *sync.Mutex
	pos      map[string]int
	parts    []*part
	taken    map[partKey]*part
	services map[string]service
	members  []*instance
	bundles  []*bundle
}

func newBuilder(pos map[string]int) *builder {
	return &builder{mu: &sync.Mutex{}, pos: pos, taken: map[partKey]*part{}, services: map[string]service{}}
}

func (rt *Runtime) hostedBuilder(pos map[string]int) *builder {
	b := newBuilder(pos)
	for name, v := range rt.hostProvides {
		b.services[name] = service{v: v}
	}
	return b
}

func (b *builder) add(p *part) error {
	if (p.key.slot == slotIngress || p.key.slot == slotAPI) && (p.route.Path == "/admin" || strings.HasPrefix(p.route.Path, "/admin/")) {
		return errors.New("/admin is reserved for the host management interface")
	}
	if (p.key.slot == slotIngress || p.key.slot == slotAPI) && (p.route.Path == "/v1/models" || strings.HasPrefix(p.route.Path, "/v1/models/")) {
		return errors.New("/v1/models is reserved for the host model list interface")
	}
	if q, ok := b.taken[p.key]; ok {
		return fmt.Errorf("slot %s, key %q: already taken by plugin %s in this plugin set", p.key.slot, p.key.key, q.owner.id)
	}
	b.taken[p.key] = p
	b.parts = append(b.parts, p)
	return nil
}

func (b *builder) remove(p *part) {
	if b.taken[p.key] == p {
		delete(b.taken, p.key)
	}
	b.parts = slices.DeleteFunc(b.parts, func(q *part) bool { return q == p })
}

func (b *builder) adopt(in *instance, republished bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ps := slices.Clone(in.parts)
	bd := in.repub
	if !republished {
		bd = nil
	}
	if bd != nil {
		ps = append(ps, bd.parts...)
	}
	for _, p := range ps {
		if q, ok := b.taken[p.key]; ok {
			return fmt.Errorf("slot %s, key %q: now taken by plugin %s", p.key.slot, p.key.key, q.owner.id)
		}
	}
	for name := range in.provided {
		if s, ok := b.services[name]; ok {
			return fmt.Errorf("service %q: now provided by plugin %s", name, s.by.id)
		}
	}
	for _, p := range ps {
		b.taken[p.key] = p
		b.parts = append(b.parts, p)
	}
	for name, v := range in.provided {
		b.services[name] = service{v: v, by: in}
	}
	b.members = append(b.members, in)
	if bd != nil {
		b.bundles = append(b.bundles, bd)
	}
	return nil
}

func (b *builder) drop(in *instance) {
	for _, p := range slices.Clone(b.parts) {
		if p.owner == in {
			b.remove(p)
		}
	}
	for name, s := range b.services {
		if s.by == in {
			delete(b.services, name)
		}
	}
	b.members = slices.DeleteFunc(b.members, func(m *instance) bool { return m == in })
}

func (b *builder) provider(name string) *instance {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services[name].by
}

func (b *builder) missing(m contract.Manifest) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, s := range m.Requires {
		if _, ok := b.services[s]; !ok {
			out = append(out, s)
		}
	}
	return out
}

type Set struct {
	gen         uint64
	kinds       map[string]hook.Part[contract.Kind]
	upstreams   map[string]hook.Part[contract.Upstream]
	protocols   map[string]string
	strategies  map[string]hook.Part[contract.Strategy]
	policies    map[string]hook.Part[contract.Policy]
	ingress     map[contract.Route]hook.Part[contract.Ingress]
	apis        map[contract.Route]hook.Part[http.Handler]
	translators map[[2]string]hook.Part[contract.Translator]
	cache       *hook.Part[contract.Cache]
	store       *hook.Part[contract.Store]
	storeBy     *instance
	auth        []hook.Part[contract.Auth]
	transform   []hook.Part[contract.Transform]
	meter       []hook.Part[contract.Meter]
	observers   []hook.Part[*hook.ObserveQueue]
	sinks       []hook.Part[contract.Sink]
	services    map[string]service
	members     []*instance
	bundles     []*bundle

	cl       *cleaner
	inflight atomic.Int64
	retired  atomic.Bool
	drained  sync.Once

	drainedCh chan struct{}
}

func (s *Set) Gen() uint64 { return s.gen }

func (s *Set) Service(name string) (any, bool) {
	v, ok := s.services[name]
	return v.v, ok
}

func (s *Set) unrequired(hostReads map[string]bool) []string {
	required := map[string]bool{}
	for _, m := range s.members {
		for _, name := range m.m.Requires {
			required[name] = true
		}
	}
	var out []string
	for name, sv := range s.services {
		if sv.by != nil && !required[name] && !hostReads[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func get[K comparable, T any](m map[K]hook.Part[T], k K) (hook.Part[T], bool) {
	p, ok := m[k]
	return p, ok
}

func one[T any](p *hook.Part[T]) (hook.Part[T], bool) {
	if p == nil {
		return hook.Part[T]{}, false
	}
	return *p, true
}

func (s *Set) Kind(name string) (hook.Part[contract.Kind], bool) { return get(s.kinds, name) }

func (s *Set) Kinds() map[string]hook.Part[contract.Kind] { return maps.Clone(s.kinds) }

func (s *Set) UpstreamProtocols() map[string]string { return maps.Clone(s.protocols) }

func (s *Set) Upstream(name string) (hook.Part[contract.Upstream], bool) {
	return get(s.upstreams, name)
}

func (s *Set) Strategy(name string) (hook.Part[contract.Strategy], bool) {
	return get(s.strategies, name)
}

func (s *Set) Policy(name string) (hook.Part[contract.Policy], bool) {
	return get(s.policies, name)
}

func (s *Set) Policies() map[string]hook.Part[contract.Policy] {
	return maps.Clone(s.policies)
}

func (s *Set) Ingress(r contract.Route) (hook.Part[contract.Ingress], bool) {
	return get(s.ingress, r)
}

func (s *Set) HasIngress() bool { return len(s.ingress) > 0 }

func (s *Set) API(r contract.Route) (hook.Part[http.Handler], bool) { return get(s.apis, r) }

func (s *Set) Translator(from, to string) (hook.Part[contract.Translator], bool) {
	return get(s.translators, [2]string{from, to})
}

func (s *Set) Cache() (hook.Part[contract.Cache], bool) { return one(s.cache) }

func (s *Set) Store() (hook.Part[contract.Store], bool) { return one(s.store) }

func (s *Set) SameStore(o *Set) bool { return s.storeBy == o.storeBy }

func (s *Set) Auth() []hook.Part[contract.Auth] { return s.auth }

func (s *Set) Transform() []hook.Part[contract.Transform] { return s.transform }

func (s *Set) Meter() []hook.Part[contract.Meter] { return s.meter }

func (s *Set) Observers() []hook.Part[*hook.ObserveQueue] { return s.observers }

func (s *Set) Sinks() []hook.Part[contract.Sink] { return s.sinks }

func (b *builder) freeze(gen uint64, cl *cleaner) *Set {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &Set{
		gen:         gen,
		kinds:       map[string]hook.Part[contract.Kind]{},
		upstreams:   map[string]hook.Part[contract.Upstream]{},
		protocols:   map[string]string{},
		strategies:  map[string]hook.Part[contract.Strategy]{},
		policies:    map[string]hook.Part[contract.Policy]{},
		ingress:     map[contract.Route]hook.Part[contract.Ingress]{},
		apis:        map[contract.Route]hook.Part[http.Handler]{},
		translators: map[[2]string]hook.Part[contract.Translator]{},
		services:    maps.Clone(b.services),
		members:     slices.Clone(b.members),
		bundles:     slices.Clone(b.bundles),
		cl:          cl,
		drainedCh:   make(chan struct{}),
	}
	ps := slices.Clone(b.parts)
	pos := func(p *part) int {
		if i, ok := b.pos[p.owner.id]; ok {
			return i
		}
		return math.MaxInt
	}
	slices.SortStableFunc(ps, func(x, y *part) int { return pos(x) - pos(y) })
	for _, p := range ps {
		id := p.owner.id
		switch p.key.slot {
		case slotKind:
			s.kinds[p.key.key] = hook.Part[contract.Kind]{PluginID: id, Impl: p.impl.(contract.Kind)}
		case slotUpstream:
			s.upstreams[p.key.key] = hook.Part[contract.Upstream]{PluginID: id, Impl: p.impl.(contract.Upstream)}
			s.protocols[p.key.key] = p.protocol
		case slotStrategy:
			s.strategies[p.key.key] = hook.Part[contract.Strategy]{PluginID: id, Impl: p.impl.(contract.Strategy)}
		case slotPolicy:
			s.policies[p.key.key] = hook.Part[contract.Policy]{PluginID: id, Impl: p.impl.(contract.Policy)}
		case slotIngress:
			s.ingress[p.route] = hook.Part[contract.Ingress]{PluginID: id, Impl: p.impl.(contract.Ingress)}
		case slotAPI:
			s.apis[p.route] = hook.Part[http.Handler]{PluginID: id, Impl: p.impl.(http.Handler)}
		case slotTranslator:
			s.translators[p.pair] = hook.Part[contract.Translator]{PluginID: id, Impl: p.impl.(contract.Translator)}
		case slotCache:
			s.cache = &hook.Part[contract.Cache]{PluginID: id, Impl: p.impl.(contract.Cache)}
		case slotStore:
			s.store = &hook.Part[contract.Store]{PluginID: id, Impl: p.impl.(contract.Store)}
			s.storeBy = p.owner
		case slotAuth:
			s.auth = append(s.auth, hook.Part[contract.Auth]{PluginID: id, Impl: p.impl.(contract.Auth)})
		case slotTransform:
			s.transform = append(s.transform, hook.Part[contract.Transform]{PluginID: id, Impl: p.impl.(contract.Transform)})
		case slotMeter:
			s.meter = append(s.meter, hook.Part[contract.Meter]{PluginID: id, Impl: p.impl.(contract.Meter)})
		case slotObserver:
			s.observers = append(s.observers, hook.Part[*hook.ObserveQueue]{PluginID: id, Impl: p.impl.(*hook.ObserveQueue)})
		case slotSink:
			s.sinks = append(s.sinks, hook.Part[contract.Sink]{PluginID: id, Impl: p.impl.(contract.Sink)})
		}
	}
	return s
}

var errClosed = errors.New("pluginrt: the Ctx is valid only while Apply runs (a Republish Registry only while its fn runs)")

type registry struct{ s *session }

var _ contract.Registry = registry{}

func (r registry) Kind(name string, k contract.Kind) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotKind, name}, impl: k}, k == nil)
}

func (r registry) Upstream(name string, u contract.Upstream) (contract.Undo, error) {
	p := &part{key: partKey{slotUpstream, name}, impl: u}
	if u != nil {
		p.protocol = u.Protocol()
	}
	return r.s.register(p, u == nil)
}

func (r registry) Strategy(name string, st contract.Strategy) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotStrategy, name}, impl: st}, st == nil)
}

func (r registry) Policy(name string, p contract.Policy) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotPolicy, name}, impl: p}, p == nil)
}

func (r registry) Ingress(route contract.Route, in contract.Ingress) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotIngress, route.Method + " " + route.Path}, route: route, impl: in}, in == nil)
}

func (r registry) API(route contract.Route, h http.Handler) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotAPI, route.Method + " " + route.Path}, route: route, impl: h}, h == nil)
}

func (r registry) Translator(from, to string, t contract.Translator) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slotTranslator, from + "\x00" + to}, pair: [2]string{from, to}, impl: t}, t == nil)
}

func (r registry) Cache(c contract.Cache) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slot: slotCache}, impl: c}, c == nil)
}

func (r registry) Store(st contract.Store) (contract.Undo, error) {
	return r.s.register(&part{key: partKey{slot: slotStore}, impl: st}, st == nil)
}

func (r registry) Auth(pluginID string, a contract.Auth) (contract.Undo, error) {
	return r.s.chain(slotAuth, pluginID, a, a == nil)
}

func (r registry) Transform(pluginID string, t contract.Transform) (contract.Undo, error) {
	return r.s.chain(slotTransform, pluginID, t, t.Request == nil && t.Try == nil && t.Reply == nil)
}

func (r registry) Meter(pluginID string, m contract.Meter) (contract.Undo, error) {
	return r.s.chain(slotMeter, pluginID, m, m == nil)
}

func (r registry) Observer(pluginID string, o contract.Observer) (contract.Undo, error) {
	if o == nil {
		return r.s.chain(slotObserver, pluginID, nil, true)
	}
	return r.s.chain(slotObserver, pluginID, hook.NewObserveQueue(r.s.rt.guard, r.s.rt.log, pluginID, o), false)
}

func (r registry) Sink(pluginID string, sk contract.Sink) (contract.Undo, error) {
	return r.s.chain(slotSink, pluginID, sk, sk == nil)
}

func (r registry) RecordObserver(pluginID string, o contract.RecordObserver) (contract.Undo, error) {
	if o == nil {
		return r.s.chain(slotObserver, pluginID, nil, true)
	}
	return r.s.chain(slotObserver, pluginID, hook.NewRecordObserveQueue(r.s.rt.guard, r.s.rt.log, pluginID, o), false)
}
