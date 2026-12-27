package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var (
	labCaller   = contract.Caller{Tenant: "lab", KeyID: "key-1", Group: "default"}
	brokeCaller = contract.Caller{Tenant: "broke", KeyID: "key-2"}
	keys        = map[string]contract.Caller{"caller-key": labCaller, "broke-key": brokeCaller}
	account     = contract.UpstreamAccount{ID: "acct-1", Adapter: "fake", Credential: contract.NewCredential([]byte("upstream-secret"))}
)

func streamKernel() *miniKernel {
	return &miniKernel{
		in: &streamIngress{kind: "fake-stream-kind"}, kind: &streamKind{}, up: &streamUpstream{},
		auth: &staticAuth{keys: keys}, meter: newLedger(), account: account, obs: &recordingObserver{},
	}
}

func shortKernel(status int) *miniKernel {
	return &miniKernel{
		in: &shortIngress{kind: "fake-short-kind"}, kind: &shortKind{}, up: &shortUpstream{status: status},
		auth: &staticAuth{keys: keys}, meter: newLedger(), account: account,
	}
}

func post(t *testing.T, body, key string, kv ...string) *http.Request {
	t.Helper()
	return postCtx(t.Context(), t, body, key, kv...)
}

func postCtx(ctx context.Context, t *testing.T, body, key string, kv ...string) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/fake", strings.NewReader(body))
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		r.Header.Add(kv[i], kv[i+1])
	}
	return r
}

func TestStreamFakesEventsPassChecker(t *testing.T) {
	t.Parallel()
	call := &contract.Call{ID: "c", Stream: true}
	try := &contract.Attempt{CallID: "c", Seq: 1, Request: contract.AttemptRequest{Body: []byte(`{"model":"m","prompt":"p"}`)}}
	reply, err := (&streamUpstream{}).Send(t.Context(), call, try, account)
	if err != nil || reply.Stream == nil || reply.Result != nil {
		t.Fatalf("Send = %+v, %v; want a stream", reply, err)
	}
	s := contract.CheckStream(reply.Stream)
	got := classes(drain(t, s))
	want := []contract.EventClass{
		contract.EventMetadata, contract.EventThinking, contract.EventContent,
		contract.EventIrreversible, contract.EventUsage, contract.EventEnd,
	}
	if !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if q := s.Quota(); q == nil || len(q.Windows) != 1 || q.Windows[0].Name != "5h" {
		t.Errorf("quota after the end = %+v", q)
	}
}

func TestIngressDecodeEncodeInverse(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	streamIn := &streamIngress{}
	body := []byte(`{"model":"m","stream":true,"session":"s1","prompt":"hi","structured":true}`)
	dec, err := streamIn.Decode(ctx, &contract.Envelope{}, body)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Model != "m" || !dec.Stream || dec.Session != "s1" {
		t.Errorf("decoded %+v", dec)
	}
	again, err := streamIn.Encode(ctx, nil, dec.IR)
	if err != nil {
		t.Fatal(err)
	}
	dec2, err := streamIn.Decode(ctx, &contract.Envelope{}, again)
	if err != nil || *dec2.IR.(*streamIR) != *dec.IR.(*streamIR) {
		t.Errorf("Decode(Encode(ir)) = %+v, want %+v", dec2.IR, dec.IR)
	}

	shortIn := &shortIngress{}
	raw := []byte(`{"model":"one","state":{},"questions":[]}`)
	sdec, err := shortIn.Decode(ctx, &contract.Envelope{}, raw)
	if err != nil || sdec.Model != "one" || sdec.Stream {
		t.Fatalf("short decode = %+v, %v", sdec, err)
	}
	if out, err := shortIn.Encode(ctx, nil, sdec.IR); err != nil || string(out) != string(raw) {
		t.Errorf("short Encode(Decode(b)) = %s, %v", out, err)
	}
	_, err = shortIn.Decode(ctx, &contract.Envelope{}, []byte("not json"))
	var rej *contract.Reject
	if !errors.As(err, &rej) || rej.Status != 400 {
		t.Errorf("a malformed body is not refused with 400: %v", err)
	}
}

func TestStreamKindNothingProducedIsTransient(t *testing.T) {
	t.Parallel()
	call := &contract.Call{Stream: true, IR: &streamIR{Model: "m"}}
	ans := contract.Answer{Events: []contract.Event{
		{Class: contract.EventMetadata}, {Class: contract.EventUsage}, {Class: contract.EventEnd, FinishReason: "stop"},
	}}
	_, err := (&streamKind{}).Complete(t.Context(), call, ans, nil)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Category != contract.Transient || f.Validate() != nil {
		t.Errorf("Complete = %v, want a valid Transient failure", err)
	}
}

func TestStreamKindUnparsedStructuredIsResultInvalid(t *testing.T) {
	t.Parallel()
	call := &contract.Call{Stream: true, IR: &streamIR{Model: "m", Structured: true}}
	ans := contract.Answer{Events: []contract.Event{
		{Class: contract.EventContent, Payload: streamDelta{Type: "text", Text: "{not json"}},
		{Class: contract.EventEnd, FinishReason: "stop"},
	}}
	_, err := (&streamKind{}).Complete(t.Context(), call, ans, nil)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Category != contract.ResultInvalid {
		t.Errorf("Complete = %v, want ResultInvalid", err)
	}
}

type recordingSub struct {
	calls []any
	res   *contract.Result
}

func (s *recordingSub) SubAttempt(_ context.Context, ir any) (*contract.Result, error) {
	s.calls = append(s.calls, ir)
	return s.res, nil
}

func TestStreamKindReasksThroughSubAttempt(t *testing.T) {
	t.Parallel()
	ir := &streamIR{Model: "m", Prompt: "give json", Structured: true}
	call := &contract.Call{Stream: false, IR: ir}
	first := &contract.Result{Payload: streamDelta{Type: "text", Text: "sure! {"}, FinishReason: "stop"}
	second := &contract.Result{Payload: streamDelta{Type: "text", Text: `{"ok":true}`}, FinishReason: "stop"}
	sub := &recordingSub{res: second}

	got, err := (&streamKind{}).Complete(t.Context(), call, contract.Answer{Result: first}, sub)
	if err != nil {
		t.Fatal(err)
	}
	if got.Result != second {
		t.Errorf("Complete returned %+v, want the re-ask's result", got.Result)
	}
	if len(sub.calls) != 1 {
		t.Fatalf("sub-attempts: %d, want 1", len(sub.calls))
	}
	asked, ok := sub.calls[0].(*streamIR)
	if !ok || asked.Prompt != "give json" || !strings.Contains(asked.Feedback, "sure! {") {
		t.Errorf("re-asked with %+v", sub.calls[0])
	}
	if ir.Feedback != "" {
		t.Error("the re-ask changed the call's own IR")
	}
}

func TestStreamChainEndToEnd(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.tr = contract.Transform{Request: &renameModel{from: "alias", to: "m"}, Try: &renameModel{}, Reply: &renameModel{}}
	out := k.serve(t, post(t, `{"model":"alias","stream":true,"prompt":"hi"}`, "caller-key", "X-Godwit-Deadline", "30"))

	if out.outcome.Kind != contract.OutcomeSuccess {
		t.Fatalf("outcome = %+v; body %s", out.outcome, out.w.Body)
	}
	if ct := out.w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
	body := out.w.Body.String()

	if !strings.Contains(body, "h***o") || strings.Contains(body, "hello") || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Errorf("body = %q", body)
	}
	if out.quota == nil || out.quota.Windows[0].Used != 12.5 {
		t.Errorf("quota = %+v", out.quota)
	}
	m := k.meter.(*ledgerMeter)
	if u := m.recorded["call-1/1"]; u["output_tokens"].Value != 5 {
		t.Errorf("recorded usage %v", u)
	}
	if s, ok := m.settled["call-1"]; !ok || s.Outcome != contract.OutcomeSuccess {
		t.Errorf("settled %+v", m.settled)
	}
	if got := m.models["call-1/1"]; got != "m" {
		t.Errorf("recorded against model %q, want the attempt's %q", got, "m")
	}
	if len(k.obs.events) != 6 {
		t.Errorf("observer saw %v", k.obs.events)
	}
}

func TestShortChainEndToEnd(t *testing.T) {
	t.Parallel()
	k := shortKernel(http.StatusOK)
	out := k.serve(t, post(t, `{"model":"one","state":{},"questions":["q"]}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeSuccess || out.w.Code != 200 {
		t.Fatalf("outcome %+v, code %d", out.outcome, out.w.Code)
	}
	if !json.Valid(out.w.Body.Bytes()) || !strings.Contains(out.w.Body.String(), `"answers"`) {
		t.Errorf("body %s", out.w.Body)
	}
	m := k.meter.(*ledgerMeter)
	if u := m.recorded["call-1/1"]; len(u) != 1 || u["input_tokens"].Value != 21 {
		t.Errorf("recorded %v", u)
	}
}

func TestShortChainOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		status     int
		key        string
		body       string
		header     []string
		wantKind   contract.OutcomeKind
		wantCode   int
		retryAfter string
	}{
		{"unknown key", 200, "nobody", `{"model":"one"}`, nil, contract.OutcomeRefused, 401, ""},
		{"revoked key", 200, "revoked-x", `{"model":"one"}`, nil, contract.OutcomeRefused, 401, ""},
		{"out of balance", 200, "broke-key", `{"model":"one"}`, nil, contract.OutcomeRefused, 402, ""},
		{"bad header", 200, "caller-key", `{"model":"one"}`, []string{"X-Godwit-Cache-Bypass", "yes"}, contract.OutcomeRefused, 400, ""},
		{"bad body", 200, "caller-key", `{`, nil, contract.OutcomeRefused, 400, ""},
		{"upstream 400", 400, "caller-key", `{"model":"one"}`, nil, contract.OutcomeRequestRejected, 400, ""},
		{"upstream 429", 429, "caller-key", `{"model":"one"}`, nil, contract.OutcomeExhausted, 503, "2"},
		{"upstream 500 unclassified", 500, "caller-key", `{"model":"one"}`, nil, contract.OutcomeExhausted, 503, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := shortKernel(tc.status).serve(t, post(t, tc.body, tc.key, tc.header...))
			if out.outcome.Kind != tc.wantKind || out.w.Code != tc.wantCode {
				t.Errorf("outcome %s, code %d; want %s, %d", out.outcome.Kind, out.w.Code, tc.wantKind, tc.wantCode)
			}
			if got := out.w.Header().Get("Retry-After"); got != tc.retryAfter {
				t.Errorf("Retry-After %q, want %q", got, tc.retryAfter)
			}
		})
	}
}

func TestStreamingRequestForShortKindRefused(t *testing.T) {
	t.Parallel()
	k := shortKernel(200)
	k.in = &streamIngress{kind: "fake-short-kind"}
	out := k.serve(t, post(t, `{"model":"one","stream":true,"prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != 400 {
		t.Errorf("outcome %+v, code %d", out.outcome, out.w.Code)
	}
}

func TestStructuredReaskEndToEnd(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.up = &streamUpstream{reply: func(seq int) string {
		if seq == 1 {
			return "not json"
		}
		return `{"ok":true}`
	}}
	out := k.serve(t, post(t, `{"model":"m","prompt":"p","structured":true}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeSuccess || !strings.Contains(out.w.Body.String(), `{\"ok\":true}`) {
		t.Fatalf("outcome %+v, body %s", out.outcome, out.w.Body)
	}
	m := k.meter.(*ledgerMeter)
	if len(m.recorded) != 2 {
		t.Errorf("recorded %v, want both attempts", m.recorded)
	}
}

func TestCacheRoundTripThroughKind(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	kind := &streamKind{}
	cache := &memoryCache{}
	call := &contract.Call{Stream: true, Caller: labCaller, IR: &streamIR{Model: "m", Prompt: "p"}}
	events := []contract.Event{
		{Class: contract.EventThinking, Payload: streamDelta{Type: "think"}},
		{Class: contract.EventContent, Payload: streamDelta{Type: "text", Text: "hel"}},
		{Class: contract.EventContent, Payload: streamDelta{Type: "text", Text: "lo"}},
		{Class: contract.EventUsage, Usage: usage(4)},
		{Class: contract.EventEnd, FinishReason: "stop"},
	}
	ok, err := kind.Storable(ctx, call, contract.Answer{Events: events})
	if err != nil || !ok {
		t.Fatalf("Storable = %v, %v", ok, err)
	}
	key, err := kind.CacheKey(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := kind.Summarize(ctx, call, events)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Store(ctx, call, key, sum); err != nil {
		t.Fatal(err)
	}
	hit, err := cache.Lookup(ctx, call, key)
	if err != nil || hit == nil {
		t.Fatalf("Lookup = %v, %v", hit, err)
	}
	reply, err := kind.Replay(ctx, call, hit)
	if err != nil || reply.Stream == nil {
		t.Fatalf("Replay = %+v, %v", reply, err)
	}
	got := drain(t, contract.CheckStream(reply.Stream))
	if c := classes(got); !slices.Equal(c, []contract.EventClass{contract.EventContent, contract.EventUsage, contract.EventEnd}) {
		t.Errorf("replayed %v", c)
	}
	if got[0].Payload.(streamDelta).Text != "hello" || got[1].Usage["input_tokens"].Value != 4 {
		t.Errorf("replayed %+v", got)
	}
	other := &contract.Call{Stream: true, Caller: labCaller, Controls: contract.Controls{CacheNamespace: "exp-2"}, IR: call.IR}
	if k2, _ := kind.CacheKey(ctx, other); k2 == key {
		t.Error("the namespace does not enter the cache key")
	}
}

func TestMeterIdempotence(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m := newLedger()
	call := &contract.Call{ID: "c1", Caller: labCaller, Estimate: usage(10)}
	if err := m.Reserve(ctx, call); err != nil {
		t.Fatal(err)
	}
	for _, v := range []float64{3, 99} {
		if err := m.Record(ctx, call, &contract.Attempt{CallID: "c1", Seq: 1}, usage(v)); err != nil {
			t.Fatal(err)
		}
	}
	if m.recorded["c1/1"]["input_tokens"].Value != 3 {
		t.Errorf("a duplicate record replaced the first: %v", m.recorded)
	}
	for range 2 {
		if err := m.Refund(ctx, call); err != nil {
			t.Fatal(err)
		}
	}
	if _, left := m.reserved["c1"]; left {
		t.Error("refund left the reservation")
	}
}

func TestStrategyAndPermutation(t *testing.T) {
	t.Parallel()
	cands := []contract.Candidate{
		{AccountID: "a", Weight: 1, Cooling: true},
		{AccountID: "b", Weight: 1, Quota: []contract.QuotaWindow{{Name: "5h", Used: 80}}},
		{AccountID: "c", Weight: 1, Quota: []contract.QuotaWindow{{Name: "5h", Used: 10}}},
	}
	order, err := leastUsed{}.Order(t.Context(), &contract.Call{}, cands)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []int{2, 1, 0}) {
		t.Errorf("order = %v, want [2 1 0]", order)
	}
	for _, ok := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
		if err := contract.ValidatePermutation(3, ok); err != nil {
			t.Errorf("ValidatePermutation(3, %v) = %v", ok, err)
		}
	}
	for name, bad := range map[string][]int{
		"one missing":       {0, 1},
		"one extra":         {0, 1, 2, 2},
		"one repeated":      {0, 1, 1},
		"not a candidate":   {0, 1, 3},
		"negative":          {0, 1, -1},
		"empty for three":   {},
		"extra and missing": {0, 0, 0},
	} {
		if err := contract.ValidatePermutation(3, bad); err == nil {
			t.Errorf("%s: ValidatePermutation(3, %v) accepted it", name, bad)
		}
	}
	if err := contract.ValidatePermutation(0, nil); err != nil {
		t.Errorf("no candidates: %v", err)
	}
}

func TestTranslatorRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	tr := envelopeTranslator{}
	req, err := tr.Request(ctx, nil, nil, []byte(`{"model":"m"}`))
	if err != nil || string(req) != `{"v2":{"model":"m"}}` {
		t.Fatalf("Request = %s, %v", req, err)
	}
	rt, err := tr.Response(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := rt.Event(ctx, contract.Event{Class: contract.EventContent, Raw: []byte(`{"v2":{"type":"text"}}`), Protocol: wrappedProto})
	if err != nil || len(evs) != 1 || string(evs[0].Raw) != `{"type":"text"}` || evs[0].Protocol != streamProto || evs[0].Class != contract.EventContent {
		t.Errorf("Event = %+v, %v", evs, err)
	}
	if _, err := rt.Result(ctx, &contract.Result{Raw: []byte(`{"other":1}`)}); err == nil {
		t.Error("an untranslatable result was accepted")
	}
}

func TestRegistryOnlyOnePerKey(t *testing.T) {
	t.Parallel()
	reg := &fakeRegistry{}
	enable := func(r contract.Registry) ([]contract.Undo, error) {
		var undos []contract.Undo
		add := func(u contract.Undo, err error) error {
			if err != nil {
				return err
			}
			undos = append(undos, u)
			return nil
		}
		for _, err := range []error{
			add(r.Kind("fake-stream-kind", &streamKind{})),
			add(r.Upstream("fake", &streamUpstream{})),
			add(r.Strategy("least-used", leastUsed{})),
			add(r.Ingress(contract.Route{Method: "POST", Path: "/v1/fake"}, &streamIngress{})),
			add(r.API(contract.Route{Method: "GET", Path: "/health"}, healthHandler)),
			add(r.Translator(streamProto, wrappedProto, envelopeTranslator{})),
			add(r.Cache(&memoryCache{})),
			add(r.Store(&memoryStore{})),
			add(r.Auth("static", &staticAuth{})),
			add(r.Transform("rename", contract.Transform{Request: &renameModel{}})),
			add(r.Meter("ledger", newLedger())),
			add(r.Observer("rec", &recordingObserver{})),
			add(r.Sink("mem", &memorySink{})),
		} {
			if err != nil {
				return undos, err
			}
		}
		return undos, nil
	}
	undos, err := enable(reg)
	if err != nil || len(undos) != 13 {
		t.Fatalf("enable: %d undos, %v", len(undos), err)
	}
	if _, err := reg.Cache(&memoryCache{}); err == nil {
		t.Error("a second cache was registered")
	}
	if _, err := reg.API(contract.Route{Method: "POST", Path: "/v1/fake"}, healthHandler); err == nil {
		t.Error("a route served by an ingress was registered again")
	}
	for _, u := range undos {
		u()
		u()
	}
	if _, err := enable(reg); err != nil {
		t.Errorf("enable after undo: %v", err)
	}
}

func TestStoreAndSinkAndObserver(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st := &memoryStore{}

	const version = contract.CredentialVersion("d603cb8c0e82e399af000bff2e2cd54befbd6973524aade54ce4421beccdf686")
	want := contract.State{
		Cooldowns: []contract.CooldownRecord{
			{AccountID: "a", Model: "m", UpstreamModel: "m", Until: at.Add(time.Hour)},
			{AccountID: "b", UntilCredentialChange: true, CredentialVersion: version},
		},
		Quotas:     []contract.QuotaRecord{{AccountID: "a", Windows: []contract.QuotaWindow{{Name: "7d", Used: 3}}, ObservedAt: at}},
		Affinities: []contract.AffinityRecord{{Session: "s", AccountID: "a", Turn: 2, CacheRead: 2048, At: at}},
	}
	if err := st.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(ctx)
	if err != nil || len(got.Cooldowns) != 2 || got.Cooldowns[1].CredentialVersion != version {
		t.Errorf("Load = %+v, %v", got, err)
	}
	rec := contract.Record{
		Kind: contract.RecordAttempt, At: at, CallID: "c", Seq: 1, AccountID: "a",
		Category: contract.Transient, Status: 503, FirstEvent: 300 * time.Millisecond, Generation: 2 * time.Second,
		Usage: usage(3),
	}
	sink := &memorySink{}
	if err := sink.Write(ctx, []contract.Record{rec, {Kind: contract.RecordCallFailure, CallID: "c", Outcome: contract.OutcomeExhausted, Status: 503}}); err != nil {
		t.Fatal(err)
	}
	obs := &recordingObserver{}
	obs.ObserveRecord(ctx, rec)
	if len(sink.rows) != 2 || len(obs.records) != 1 {
		t.Errorf("sink %d rows, observer %d records", len(sink.rows), len(obs.records))
	}
	w := httptest.NewRecorder()
	healthHandler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/health", nil))
	if w.Code != http.StatusNoContent {
		t.Errorf("api handler answered %d", w.Code)
	}
}

func TestRequestRewriteRefuses(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.tr = contract.Transform{Request: &renameModel{}}
	out := k.serve(t, post(t, `{"model":"m","prompt":"forbidden"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusForbidden {
		t.Errorf("outcome %+v, code %d", out.outcome, out.w.Code)
	}
	if m := k.meter.(*ledgerMeter); len(m.reserved) != 0 {
		t.Error("a refused call reserved")
	}
}

func TestStreamCompletionFailureWritesNoEndMarker(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.up = &streamUpstream{reply: func(int) string { return "not json" }}
	out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p","structured":true}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeResultInvalid {
		t.Fatalf("outcome %+v, want result_invalid", out.outcome)
	}
	body := out.w.Body.String()
	if strings.Contains(body, "[DONE]") || strings.Contains(body, `"type":"stop"`) {
		t.Errorf("the caller got the end marker of a failed answer: %q", body)
	}
	if !strings.HasSuffix(body, "data: {\"error\":\"result_invalid\"}\n\n") {
		t.Errorf("body does not end in the in-stream error: %q", body)
	}
}

func TestInternalErrorReadBeforeWrappedFailure(t *testing.T) {
	t.Parallel()
	inner := &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "bad"}
	err := fmt.Errorf("attempt: %w", &contract.InternalError{Message: "upstream adapter", Err: inner})
	if o := classify(t.Context(), err); o.Kind != contract.OutcomeInternal {
		t.Errorf("classify = %+v, want internal_error", o)
	}
}

type reserveCounter struct {
	*ledgerMeter
	reserves int
}

func (m *reserveCounter) Reserve(ctx context.Context, call *contract.Call) error {
	m.reserves++
	return m.ledgerMeter.Reserve(ctx, call)
}

func TestInvalidEstimateIsInternalAndReservesNothing(t *testing.T) {
	t.Parallel()
	k := shortKernel(http.StatusOK)
	k.kind = &shortKind{badEstimate: true}
	meter := &reserveCounter{ledgerMeter: newLedger()}
	k.meter = meter
	out := k.serve(t, post(t, `{"model":"one","state":{},"questions":["q"]}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeInternal || out.w.Code != http.StatusInternalServerError {
		t.Errorf("outcome %+v, code %d; want internal_error, 500", out.outcome, out.w.Code)
	}
	if meter.reserves != 0 {
		t.Errorf("Reserve was called %d times for a call whose estimate is invalid", meter.reserves)
	}
}

func TestFailedAttemptUsageRecorded(t *testing.T) {
	t.Parallel()
	k := shortKernel(http.StatusBadRequest)
	out := k.serve(t, post(t, `{"model":"one"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRequestRejected {
		t.Fatalf("outcome %+v", out.outcome)
	}
	m := k.meter.(*ledgerMeter)
	if u := m.recorded["call-1/1"]; u["input_tokens"].Value != 9 {
		t.Errorf("recorded %v, want the failure's 9 input tokens", m.recorded)
	}
}

func TestReaskStoppedByDeadline(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	ctx, cancel := context.WithDeadline(t.Context(), at)
	defer cancel()
	call := &contract.Call{ID: "call-1", IR: &streamIR{Model: "m", Prompt: "p", Structured: true}}
	first := &contract.Result{Payload: streamDelta{Type: "text", Text: "not json"}, FinishReason: "stop"}
	_, err := (&streamKind{}).Complete(ctx, call, contract.Answer{Result: first}, subAttempter{k: k, call: call})
	var stop *contract.Stopped
	if !errors.As(err, &stop) || stop.Reason != contract.StopDeadline || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Complete = %v, want the kernel's deadline stop", err)
	}
	if o := classify(ctx, err); o.Kind != contract.OutcomeDeadline || o.StatusCode() != 504 {
		t.Errorf("classify = %+v, want deadline_exceeded", o)
	}

	if o := classify(t.Context(), err); o.Kind != contract.OutcomeInternal {
		t.Errorf("classify without a stop = %+v, want internal_error", o)
	}
}

func TestRefusalWith2xxIs403(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.auth = verdictAuth{contract.AuthVerdict{Reject: &contract.Reject{Status: http.StatusOK, Message: "no"}}}
	out := k.serve(t, post(t, `{"model":"m","prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusForbidden {
		t.Errorf("outcome %+v, code %d; want refused, 403", out.outcome, out.w.Code)
	}
	if k.refusalFallbacks != 1 {
		t.Errorf("refusalFallbacks = %d, want 1", k.refusalFallbacks)
	}
}

func TestRefusalWithoutStatusIs403Uncounted(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.auth = verdictAuth{contract.AuthVerdict{Reject: &contract.Reject{Message: "no"}}}
	out := k.serve(t, post(t, `{"model":"m","prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusForbidden || k.refusalFallbacks != 0 {
		t.Errorf("outcome %+v, code %d, fallbacks %d; want refused, 403, 0", out.outcome, out.w.Code, k.refusalFallbacks)
	}
}

func TestUndecodableBodyIsRefusedWith400Explicitly(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	out := k.serve(t, post(t, `{`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusBadRequest {
		t.Errorf("outcome %+v, code %d; want refused, 400", out.outcome, out.w.Code)
	}
	if k.refusalFallbacks != 0 {
		t.Errorf("refusalFallbacks = %d, want 0: the ingress gave the 400 itself", k.refusalFallbacks)
	}
}

func TestAuthVerdictWithBothRefuses(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.auth = verdictAuth{contract.AuthVerdict{Caller: &labCaller, Reject: &contract.Reject{Status: http.StatusForbidden, Message: "no"}}}
	out := k.serve(t, post(t, `{"model":"m","prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusForbidden {
		t.Errorf("outcome %+v, code %d", out.outcome, out.w.Code)
	}
}

type verdictAuth struct{ v contract.AuthVerdict }

func (a verdictAuth) Authenticate(context.Context, *contract.Envelope) (contract.AuthVerdict, error) {
	return a.v, nil
}
