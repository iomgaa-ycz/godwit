package contract_test

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type staticAuth struct{ keys map[string]contract.Caller }

var _ contract.Auth = (*staticAuth)(nil)

func (a *staticAuth) Authenticate(_ context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	var known *contract.Caller
	for _, cred := range env.Keys {
		key := cred.Reveal()
		if bytes.HasPrefix(key, []byte("revoked-")) {
			return contract.AuthVerdict{Reject: &contract.Reject{Status: http.StatusUnauthorized, Message: "key revoked"}}, nil
		}
		if known != nil {
			continue
		}
		for k, caller := range a.keys {
			if subtle.ConstantTimeCompare([]byte(k), key) == 1 {
				c := caller
				known = &c
				break
			}
		}
	}
	return contract.AuthVerdict{Caller: known}, nil
}

type renameModel struct{ from, to string }

var (
	_ contract.RequestRewriter = (*renameModel)(nil)
	_ contract.TryRewriter     = (*renameModel)(nil)
	_ contract.ReplyRewriter   = (*renameModel)(nil)
)

func (m *renameModel) RewriteRequest(_ context.Context, _ contract.RequestInfo, body []byte) ([]byte, error) {
	if bytes.Contains(body, []byte("forbidden")) {
		return nil, &contract.Reject{Status: http.StatusForbidden, Message: "not allowed"}
	}
	return bytes.ReplaceAll(body, []byte(`"model":"`+m.from+`"`), []byte(`"model":"`+m.to+`"`)), nil
}

func (*renameModel) RewriteTry(_ context.Context, _ *contract.Call, to contract.Target, body []byte) ([]byte, error) {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, fmt.Errorf("try rewrite: %w", err)
	}
	obj["model"] = to.Model
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("try rewrite: %w", err)
	}
	return b, nil
}

func (*renameModel) WrapReply(_ context.Context, _ *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	return maskWriter{w}, func() {}
}

type maskWriter struct{ http.ResponseWriter }

func (m maskWriter) Write(b []byte) (int, error) {
	if _, err := m.ResponseWriter.Write(bytes.ReplaceAll(b, []byte("hello"), []byte("h***o"))); err != nil {
		return 0, fmt.Errorf("masked write: %w", err)
	}
	return len(b), nil
}

type memoryCache struct {
	mu sync.Mutex
	m  map[string]*contract.Result
}

var _ contract.Cache = (*memoryCache)(nil)

func (c *memoryCache) Lookup(_ context.Context, _ *contract.Call, key string) (*contract.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key], nil
}

func (c *memoryCache) Store(_ context.Context, _ *contract.Call, key string, res *contract.Result) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*contract.Result{}
	}
	c.m[key] = res
	return nil
}

type ledgerMeter struct {
	mu       sync.Mutex
	reserved map[string]float64
	recorded map[string]contract.Usage
	models   map[string]string
	settled  map[string]contract.Settlement
	refunded map[string]int
}

var _ contract.Meter = (*ledgerMeter)(nil)

func newLedger() *ledgerMeter {
	return &ledgerMeter{
		reserved: map[string]float64{}, recorded: map[string]contract.Usage{}, models: map[string]string{},
		settled: map[string]contract.Settlement{}, refunded: map[string]int{},
	}
}

func (m *ledgerMeter) Reserve(_ context.Context, call *contract.Call) error {
	if call.Caller.Tenant == "broke" {
		return &contract.Reject{Status: http.StatusPaymentRequired, Message: "out of balance"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reserved[call.ID] = call.Estimate["input_tokens"].Value
	return nil
}

func (m *ledgerMeter) Record(_ context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := fmt.Sprintf("%s/%d", call.ID, try.Seq)
	if _, done := m.recorded[key]; !done {
		m.recorded[key] = u
		m.models[key] = try.Target.Model
	}
	return nil
}

func (m *ledgerMeter) Settle(_ context.Context, call *contract.Call, s contract.Settlement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refunded[call.ID] > 0 {
		return fmt.Errorf("call %s settled after it was refunded", call.ID)
	}
	if _, done := m.settled[call.ID]; !done {
		m.settled[call.ID] = s
	}
	return nil
}

func (m *ledgerMeter) Refund(_ context.Context, call *contract.Call) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, done := m.settled[call.ID]; done {
		return fmt.Errorf("call %s refunded after it was settled", call.ID)
	}
	if m.refunded[call.ID] == 0 {
		m.refunded[call.ID] = 1
		delete(m.reserved, call.ID)
	}
	return nil
}

type leastUsed struct{}

var _ contract.Strategy = leastUsed{}

func (leastUsed) Order(_ context.Context, _ *contract.Call, cands []contract.Candidate) ([]int, error) {
	used := func(c contract.Candidate) float64 {
		most := 0.0
		for _, w := range c.Quota {
			most = max(most, w.Used)
		}
		return most
	}
	order := make([]int, len(cands))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		ca, cb := cands[a], cands[b]
		if ca.Cooling != cb.Cooling {
			if ca.Cooling {
				return 1
			}
			return -1
		}
		switch ua, ub := used(ca), used(cb); {
		case ua < ub:
			return -1
		case ua > ub:
			return 1
		}
		return 0
	})
	return order, nil
}

type envelopeTranslator struct{}

const wrappedProto = "fake-stream-v2"

var (
	_ contract.Translator         = envelopeTranslator{}
	_ contract.ResponseTranslator = envelopeTranslator{}
)

func (envelopeTranslator) Request(_ context.Context, _ *contract.Call, _ *contract.Attempt, body []byte) ([]byte, error) {
	b, err := json.Marshal(map[string]json.RawMessage{"v2": body})
	if err != nil {
		return nil, fmt.Errorf("wrap the request: %w", err)
	}
	return b, nil
}

func (envelopeTranslator) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	return envelopeTranslator{}, nil
}

func unwrap(raw []byte) ([]byte, error) {
	var w map[string]json.RawMessage
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, fmt.Errorf("unwrap: %w", err)
	}
	inner, ok := w["v2"]
	if !ok {
		return nil, fmt.Errorf("unwrap: no v2 field in %s", raw)
	}
	return inner, nil
}

func (envelopeTranslator) Event(_ context.Context, ev contract.Event) ([]contract.Event, error) {
	if ev.Raw == nil {
		return []contract.Event{ev}, nil
	}
	inner, err := unwrap(ev.Raw)
	if err != nil {
		return nil, err
	}
	ev.Raw, ev.Protocol = inner, streamProto
	return []contract.Event{ev}, nil
}

func (envelopeTranslator) Result(_ context.Context, res *contract.Result) (*contract.Result, error) {
	inner, err := unwrap(res.Raw)
	if err != nil {
		return nil, err
	}
	out := *res
	out.Raw, out.Protocol = inner, streamProto
	return &out, nil
}

type recordingObserver struct {
	mu      sync.Mutex
	records []contract.Record
	events  []contract.EventClass
}

var _ contract.Observer = (*recordingObserver)(nil)

func (o *recordingObserver) ObserveRecord(_ context.Context, rec contract.Record) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.records = append(o.records, rec)
}

func (o *recordingObserver) ObserveEvent(_ context.Context, _ *contract.Call, _ *contract.Attempt, ev contract.Event) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, ev.Class)
}

type memorySink struct {
	mu   sync.Mutex
	rows []contract.Record
}

var _ contract.Sink = (*memorySink)(nil)

func (s *memorySink) Write(_ context.Context, recs []contract.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, recs...)
	return nil
}

type memoryStore struct {
	mu    sync.Mutex
	state contract.State
}

var _ contract.Store = (*memoryStore)(nil)

func (s *memoryStore) Load(context.Context) (contract.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}

func (s *memoryStore) Save(_ context.Context, st contract.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = st
	return nil
}

var healthHandler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
})

type fakeRegistry struct {
	mu    sync.Mutex
	parts map[string]any
}

var _ contract.Registry = (*fakeRegistry)(nil)

func (r *fakeRegistry) put(key string, part any) (contract.Undo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.parts == nil {
		r.parts = map[string]any{}
	}
	if _, taken := r.parts[key]; taken {
		return nil, fmt.Errorf("%s is already registered", key)
	}
	r.parts[key] = part
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.parts, key)
		})
	}, nil
}

func (r *fakeRegistry) Kind(name string, k contract.Kind) (contract.Undo, error) {
	return r.put("kind/"+name, k)
}

func (r *fakeRegistry) Upstream(name string, u contract.Upstream) (contract.Undo, error) {
	return r.put("upstream/"+name, u)
}

func (r *fakeRegistry) Strategy(name string, s contract.Strategy) (contract.Undo, error) {
	return r.put("strategy/"+name, s)
}

func (r *fakeRegistry) Policy(name string, p contract.Policy) (contract.Undo, error) {
	return r.put("policy/"+name, p)
}

func (r *fakeRegistry) Ingress(route contract.Route, in contract.Ingress) (contract.Undo, error) {
	return r.put("route/"+route.Method+" "+route.Path, in)
}

func (r *fakeRegistry) API(route contract.Route, h http.Handler) (contract.Undo, error) {
	return r.put("route/"+route.Method+" "+route.Path, h)
}

func (r *fakeRegistry) Translator(from, to string, t contract.Translator) (contract.Undo, error) {
	return r.put("translate/"+from+">"+to, t)
}

func (r *fakeRegistry) Cache(c contract.Cache) (contract.Undo, error) { return r.put("cache", c) }
func (r *fakeRegistry) Store(s contract.Store) (contract.Undo, error) { return r.put("store", s) }

func (r *fakeRegistry) Auth(id string, a contract.Auth) (contract.Undo, error) {
	return r.put("auth/"+id, a)
}

func (r *fakeRegistry) Transform(id string, t contract.Transform) (contract.Undo, error) {
	return r.put("transform/"+id, t)
}

func (r *fakeRegistry) Meter(id string, m contract.Meter) (contract.Undo, error) {
	return r.put("meter/"+id, m)
}

func (r *fakeRegistry) Observer(id string, o contract.Observer) (contract.Undo, error) {
	return r.put("observer/"+id, o)
}

func (r *fakeRegistry) Sink(id string, s contract.Sink) (contract.Undo, error) {
	return r.put("sink/"+id, s)
}

func (r *fakeRegistry) RecordObserver(id string, o contract.RecordObserver) (contract.Undo, error) {
	return r.put("observer/"+id, o)
}
