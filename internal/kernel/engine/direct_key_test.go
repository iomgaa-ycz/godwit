package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	upKey   = "tok-up-1"
	poolKey = "tok-pool-1"

	protoA = "proto-a"
)

func withDirect(f *fx) {
	f.accounts = []account.Account{
		{ID: "a1", Adapter: "up", Models: []string{"m", "m2"}, Credential: contract.NewCredential([]byte(poolKey))},
		{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true},
	}
	f.opts.AllowDirectKeys = true
	f.auth.caller = &contract.Caller{KeyID: "key-1", DirectKey: true}
}

func (f *fx) directReq(model string, stream bool) *http.Request {
	r := f.req(body(model, stream))
	r.Header.Set(headerUpstreamKey, upKey)
	return r
}

func holdsKey(v any, key string) bool {
	return walkKey(reflect.ValueOf(v), []byte(key), map[seenKey]bool{}, 0)
}

const maxKeyDepth = 256

type seenKey struct {
	p uintptr
	n int
	t reflect.Type
}

var credentialType = reflect.TypeFor[contract.Credential]()

func walkKey(v reflect.Value, key []byte, seen map[seenKey]bool, depth int) bool {
	if !v.IsValid() {
		return false
	}
	if depth > maxKeyDepth {
		return true
	}
	switch v.Kind() {
	case reflect.String:
		return strings.Contains(v.String(), string(key))
	case reflect.Pointer:
		k := seenKey{p: v.Pointer(), t: v.Type()}
		if v.IsNil() || seen[k] {
			return false
		}
		seen[k] = true
		return walkKey(v.Elem(), key, seen, depth+1)
	case reflect.Interface:
		return !v.IsNil() && walkKey(v.Elem(), key, seen, depth+1)
	case reflect.Struct:
		if v.Type() == credentialType && v.CanInterface() {
			c, ok := v.Interface().(contract.Credential)
			return ok && bytes.Contains(c.Reveal(), key)
		}
		for i := range v.NumField() {
			if walkKey(v.Field(i), key, seen, depth+1) {
				return true
			}
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return bytes.Contains(v.Bytes(), key)
		}

		if v.Len() == 0 {
			return false
		}
		k := seenKey{p: v.Pointer(), n: v.Len(), t: v.Type()}
		if seen[k] {
			return false
		}
		seen[k] = true
		for i := range v.Len() {
			if walkKey(v.Index(i), key, seen, depth+1) {
				return true
			}
		}
	case reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {

			b := make([]byte, v.Len())
			for i := range b {
				b[i] = byte(v.Index(i).Uint() & 0xff)
			}
			return bytes.Contains(b, key)
		}
		for i := range v.Len() {
			if walkKey(v.Index(i), key, seen, depth+1) {
				return true
			}
		}
	case reflect.Map:
		if v.Len() == 0 {
			return false
		}
		k := seenKey{p: v.Pointer(), t: v.Type()}
		if seen[k] {
			return false
		}
		seen[k] = true
		for it := v.MapRange(); it.Next(); {
			if walkKey(it.Key(), key, seen, depth+1) || walkKey(it.Value(), key, seen, depth+1) {
				return true
			}
		}
	default:
	}
	return false
}

func pad16(s string) (a [16]byte) { copy(a[:], s); return a }
func pad32(s string) (a [32]byte) { copy(a[:], s); return a }

func TestHoldsKeyFindsKeys(t *testing.T) {
	cred := contract.NewCredential([]byte(upKey))
	for name, v := range map[string]any{
		"credential in a struct": struct{ C contract.Credential }{cred},
		"string":                 &contract.Call{Model: "x" + upKey},
		"bytes":                  contract.Call{Body: []byte("{" + upKey + "}")},
		"map":                    map[string][]string{"h": {"Bearer " + upKey}},
		"nested pointer":         &struct{ In *contract.Attempt }{&contract.Attempt{Request: contract.AttemptRequest{Body: []byte(upKey)}}},
		"interface":              contract.Call{IR: reqIR{Text: upKey}},
		"byte array":             struct{ B [32]byte }{pad32("xx" + upKey)},
		"byte array in a map":    map[string][16]byte{"k": pad16("..." + upKey)},
		"byte array in an unexported field": struct {
			b [32]byte
		}{pad32("--" + upKey)},

		"first field before its struct": func() any {
			type inner struct{ S string }
			type outer struct {
				In inner
				B  []byte
			}
			o := &outer{In: inner{S: "none"}, B: []byte(upKey)}
			return []any{&o.In, o}
		}(),

		"longer view after a shorter one": func() any {
			s := []any{"x", "Bearer " + upKey}
			return []any{s[:1], s}
		}(),

		"slice of another type at the same address": func() any {
			type wide struct {
				Arr [1]string
				Key string
			}
			w := [1]wide{{Arr: [1]string{"none"}, Key: "Bearer " + upKey}}
			return []any{w[0].Arr[:], w[:]}
		}(),
		"first field after its struct": func() any {
			type inner struct{ S string }
			type outer struct {
				In inner
				B  []byte
			}
			o := &outer{In: inner{S: "none"}, B: []byte(upKey)}
			return []any{o, &o.In}
		}(),

		"self-referencing slice": func() any {
			s := make([]any, 4)
			s[0], s[1], s[2], s[3] = s, s, s, "Bearer "+upKey
			return s
		}(),
		"self-referencing map": func() any {
			m := map[string]any{}
			m["a"], m["b"], m["c"], m["k"] = m, m, m, "Bearer "+upKey
			return m
		}(),
		"slice and map that hold each other": func() any {
			s := make([]any, 3)
			m := map[string]any{"s": s, "t": s, "key": upKey}
			s[0], s[1], s[2] = m, m, m
			return s
		}(),
		"deep chain": func() any {
			var v any = "Bearer " + upKey
			for range 40 {
				v = &struct{ Next any }{v}
			}
			return v
		}(),
	} {
		if !holdsKey(v, upKey) {
			t.Errorf("%s: the key was not found", name)
		}
	}
	if holdsKey(contract.Call{Model: "m", Body: []byte("{}"), IR: reqIR{Model: "m"}}, upKey) {
		t.Error("a key was found in a value that has none")
	}
	if holdsKey(struct{ B [8]byte }{[8]byte{1, 2, 3}}, upKey) {
		t.Error("a key was found in a byte array that has none")
	}
}

func TestHoldsKeyBeyondItsDepthMayHoldTheKey(t *testing.T) {
	chain := func(levels int, leaf any) any {
		v := leaf
		for range levels {
			v = &struct{ Next any }{v}
		}
		return v
	}
	if !holdsKey(chain(100, "none"), upKey) {
		t.Error("a value nested beyond the limit was answered as not holding the key")
	}
	if holdsKey(chain(40, "none"), upKey) {
		t.Error("a value nested within the limit, with no key, was answered as holding it")
	}
	t.Run("a slice cut short at the limit and met again", func(t *testing.T) {
		for levels := 70; levels <= 95; levels++ {
			s := []any{"Bearer " + upKey}
			wrapped := []any{s}
			if !holdsKey([]any{chain(levels, wrapped), s}, upKey) {
				t.Fatalf("%d levels deep, then a slice that holds the key, which is met again at the top: not found", levels)
			}
		}
	})
}

func TestHoldsKeyReturnsOnValuesThatHoldThemselves(t *testing.T) {
	selfSlice := make([]any, 8)
	for i := range selfSlice {
		selfSlice[i] = selfSlice
	}
	selfMap := map[string]any{}
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		selfMap[k] = selfMap
	}
	for name, v := range map[string]any{"slice": selfSlice, "map": selfMap} {
		done := make(chan bool, 1)
		go func() { done <- holdsKey(v, upKey) }()
		select {
		case found := <-done:
			if found {
				t.Errorf("%s: a key was found in a value that has none", name)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: the walk did not return within a second", name)
		}
	}
}

func TestDirectKeyRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		model  string
		status int
	}{
		{"the global switch is off", func(f *fx) { f.opts.AllowDirectKeys = false }, "m", http.StatusForbidden},
		{"the caller is not allowed", func(f *fx) { f.auth.caller.DirectKey = false }, "m", http.StatusForbidden},

		{"no template account serves the model", func(*fx) {}, "m2", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), withDirect, tc.mod)
				defer f.stop()
				rec := f.serveReq(f.directReq(tc.model, false))
				if rec.Code != tc.status {
					t.Fatalf("status %d, want %d", rec.Code, tc.status)
				}
				if f.j.count("up.Send") != 0 || f.j.count("m1.Reserve") != 0 {
					t.Fatalf("sent or reserved: %v", f.j.all())
				}
				f.wantOutcome(contract.OutcomeRefused, tc.status)
				if strings.Contains(rec.Body.String(), upKey) || strings.Contains(f.logs.String(), upKey) {
					t.Fatal("the upstream key is in the response or the log")
				}
			})
		})
	}
}

func TestEnvelopeIsCleanedBeforePluginsSeeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, func(f *fx) {
			f.in.header = http.Header{
				"Authorization":          {"Bearer " + upKey},
				"X-Api-Key":              {upKey},
				contract.HeaderKey:       {goodKey},
				"Cookie":                 {"s=" + upKey},
				"X-Session-Id":           {"s-1"},
				contract.HeaderProject:   {"p1"},
				contract.HeaderDirectKey: {"true"},
				"X-Forwarded-User":       {"someone"},
			}
		})
		defer f.stop()
		if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		want := http.Header{
			"X-Session-Id":           {"s-1"},
			contract.HeaderProject:   {"p1"},
			contract.HeaderDirectKey: {"true"},
			"X-Forwarded-User":       {"someone"},
		}
		seen := f.auth.envelopes()
		decoded := func() []contract.Envelope {
			f.in.mu.Lock()
			defer f.in.mu.Unlock()
			return append([]contract.Envelope(nil), f.in.decoded...)
		}()
		if len(seen) != 1 || len(decoded) != 1 {
			t.Fatalf("auth saw %d envelopes and decoding %d, want one each", len(seen), len(decoded))
		}
		for who, env := range map[string]contract.Envelope{"auth": seen[0], "decode": decoded[0]} {
			if !env.UpstreamKey.IsZero() {
				t.Errorf("%s was given an envelope with the upstream key in it", who)
			}
			if !reflect.DeepEqual(env.Header, want) {
				t.Errorf("%s was given headers %v, want %v", who, env.Header, want)
			}
			if holdsKey(env, upKey) {
				t.Errorf("%s was given an envelope that holds the upstream key", who)
			}
		}

		f.ups[0].mu.Lock()
		defer f.ups[0].mu.Unlock()
		if got := string(f.ups[0].accts[0].Credential.Reveal()); got != upKey {
			t.Fatalf("the adapter's account has credential %q, want the caller's", got)
		}
	})
}

func TestDirectKeySuccess(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), withDirect, func(f *fx) {
					quota := &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "w", Used: 10}}}
					f.ups[0].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						if call.Stream {
							st := f.stream(defaultEvents()...)
							st.quota = quota
							return contract.Reply{Stream: st}, nil
						}
						res := defaultResult()
						res.Quota = quota
						return contract.Reply{Result: res}, nil
					}
				})
				defer f.stop()
				rec := f.serveReq(f.directReq("m", stream))
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				if strings.Contains(rec.Body.String(), upKey) || strings.Contains(fmt.Sprint(rec.Header()), upKey) {
					t.Fatal("the upstream key is in the response")
				}

				tries, snaps, calls := f.ups[0].sent()
				if len(tries) != 1 {
					t.Fatalf("%d attempts sent", len(tries))
				}
				f.ups[0].mu.Lock()
				acct := f.ups[0].accts[0]
				f.ups[0].mu.Unlock()
				if acct.ID != "t1" || acct.Adapter != "up" || string(acct.Credential.Reveal()) != upKey {
					t.Fatalf("Send was given account %q of adapter %q with credential %q; want t1, up and the caller's key",
						acct.ID, acct.Adapter, acct.Credential.Reveal())
				}
				if snaps[0].Target.AccountID != "t1" || !calls[0].DirectKey {
					t.Fatalf("target %+v, DirectKey %t", snaps[0].Target, calls[0].DirectKey)
				}

				m := f.meters[0]
				m.mu.Lock()
				reserved, metered := append([]bool(nil), m.reserved...), append([]contract.Attempt(nil), m.tries...)
				m.mu.Unlock()
				if !reflect.DeepEqual(reserved, []bool{true}) {
					t.Fatalf("Reserve was given DirectKey %v, want [true]", reserved)
				}
				if f.j.count("m1.Settle") != 1 || f.j.count("m1.Refund") != 0 {
					t.Fatalf("the meter was not settled once: %v", f.j.all())
				}

				f.kind.mu.Lock()
				kindCalls := append([]*contract.Call(nil), f.kind.calls...)
				f.kind.mu.Unlock()
				for what, v := range map[string]any{
					"the Call Send got": calls[0], "the Attempt Send got": tries[0],
					"the Call Complete got": kindCalls[0], "the Attempt Record got": metered[0],
				} {
					if holdsKey(v, upKey) {
						t.Errorf("%s holds the upstream key", what)
					}
				}
				if !kindCalls[0].DirectKey {
					t.Error("the Call Complete got is not marked")
				}

				recs := f.records()
				attempts := recordsOf(recs, contract.RecordAttempt)
				if len(attempts) != 1 || !attempts[0].DirectKey || attempts[0].AccountID != "t1" || attempts[0].Seq != 1 {
					t.Fatalf("attempt records: %+v", attempts)
				}
				if len(recordsOf(recs, contract.RecordCallFailure)) != 0 {
					t.Fatalf("records: %+v", recs)
				}
				if holdsKey(recs, upKey) {
					t.Error("a record holds the upstream key")
				}
				if f.count(SlotEngine, "", EventAccountQuota) != 0 || f.count(SlotEngine, "", EventAccountFail) != 0 {
					t.Fatalf("the engine told the account table about a template account: %v", f.g.Counts())
				}
			})
		})
	}
}

func TestOrdinaryCallIsNotMarked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), withDirect)
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		f.ups[0].mu.Lock()
		acct, call := f.ups[0].accts[0], f.ups[0].calls[0]
		f.ups[0].mu.Unlock()
		if acct.ID != "a1" || string(acct.Credential.Reveal()) != poolKey || call.DirectKey {
			t.Fatalf("account %q credential %q, DirectKey %t; want a1, the pool's, false", acct.ID, acct.Credential.Reveal(), call.DirectKey)
		}
		if reserved := f.meters[0].reserved; !reflect.DeepEqual(reserved, []bool{false}) {
			t.Fatalf("Reserve was given DirectKey %v, want [false]", reserved)
		}
		if attempts := recordsOf(f.records(), contract.RecordAttempt); len(attempts) != 1 || attempts[0].DirectKey || attempts[0].AccountID != "a1" {
			t.Fatalf("attempt records: %+v", attempts)
		}
	})
}

func TestDirectKeySkipsTheCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, withCache(nil))
		defer f.stop()

		if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK || rec.Body.String() != "hello" {
			t.Fatalf("call 1: %d %q", rec.Code, rec.Body.String())
		}
		if f.j.count("kind.CacheKey") != 0 || f.j.count("cache.Lookup") != 0 || f.j.count("cache.Store") != 0 || f.j.count("up.Send") != 1 {
			t.Fatalf("after the call with a key: %v", f.j.all())
		}

		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("call 2: %d", rec.Code)
		}
		if f.j.count("cache.Lookup") != 1 || f.j.count("cache.Store") != 1 || f.j.count("up.Send") != 2 {
			t.Fatalf("after the ordinary call: %v", f.j.all())
		}

		if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
			t.Fatalf("call 3: %d", rec.Code)
		}
		if f.j.count("cache.Lookup") != 1 || f.j.count("cache.Store") != 1 || f.j.count("up.Send") != 3 {
			t.Fatalf("after the second call with a key: %v", f.j.all())
		}

		if rec := f.serve(false); rec.Code != http.StatusOK || f.j.count("up.Send") != 3 || f.j.count("cache.Lookup") != 2 {
			t.Fatalf("the ordinary call was not answered from the cache: %v", f.j.all())
		}
	})
}

func rejectedFailure(status int) *contract.Failure {
	return &contract.Failure{
		Category: contract.SourceDead, Status: status, Message: "key refused",
		Raw: []byte(`{"error":"key refused"}`), Protocol: protoA, Type: "t-type", Code: "t-code", Param: "t-param",
		Quota: &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "w", Used: 100}}},
	}
}

func TestDirectKeyFailureIsTheCallersRejectedRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail *contract.Failure
		want int
	}{
		{"credential refused", rejectedFailure(http.StatusUnauthorized), http.StatusUnauthorized},
		{"payment required", rejectedFailure(http.StatusPaymentRequired), http.StatusPaymentRequired},
		{"quota used up, with an account cooldown advice", func() *contract.Failure {
			f := rejectedFailure(http.StatusTooManyRequests)
			f.Cooldown = &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour), Reason: "quota"}
			return f
		}(), http.StatusTooManyRequests},

		{"no status", rejectedFailure(0), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, sendErr(tc.fail))
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))
				if rec.Code != tc.want {
					t.Fatalf("status %d, want %d", rec.Code, tc.want)
				}
				outcomes, _, _, _, _ := f.in.written()
				want := contract.Outcome{
					Kind: contract.OutcomeRequestRejected, Status: tc.fail.Status, Message: "key refused",
					Raw: tc.fail.Raw, Protocol: protoA, Type: "t-type", Code: "t-code", Param: "t-param",
				}
				if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
					t.Fatalf("outcome %+v, want %+v", outcomes, want)
				}

				f.ups[0].mu.Lock()
				ids := make([]string, 0, len(f.ups[0].accts))
				for _, a := range f.ups[0].accts {
					ids = append(ids, a.ID)
				}
				f.ups[0].mu.Unlock()
				if !reflect.DeepEqual(ids, []string{"t1"}) {
					t.Fatalf("Send was given accounts %v, want only t1", ids)
				}

				if f.count(SlotEngine, "", EventAccountFail) != 0 || f.count(SlotEngine, "", EventAccountQuota) != 0 {
					t.Fatalf("the engine told the account table about a template account: %v", f.g.Counts())
				}
				if cands, soonest := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "a1" || !soonest.IsZero() {
					t.Fatalf("pool candidates now: %+v, soonest %v", cands, soonest)
				}

				recs := f.records()
				attempts := recordsOf(recs, contract.RecordAttempt)
				fails := recordsOf(recs, contract.RecordCallFailure)
				if len(attempts) != 1 || !attempts[0].DirectKey || attempts[0].AccountID != "t1" ||
					attempts[0].Category != contract.SourceDead || attempts[0].Status != tc.fail.Status {
					t.Fatalf("attempt records: %+v", attempts)
				}
				if len(fails) != 1 || !fails[0].DirectKey || fails[0].Outcome != contract.OutcomeRequestRejected || fails[0].Status != tc.want {
					t.Fatalf("call failure records: %+v", fails)
				}
			})
		})
	}
}

func TestDirectKeyStreamRefusedBeforeTheHead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				fail := rejectedFailure(http.StatusUnauthorized)
				fail.Quota = nil
				return contract.Reply{Stream: f.stream(errEv(fail))}, nil
			}
		})
		defer f.stop()
		rec := f.serveReq(f.directReq("m", true))
		outcomes, streamErrs, _, _, started := f.in.written()
		if rec.Code != http.StatusUnauthorized || started != 0 || len(streamErrs) != 0 || len(outcomes) != 1 ||
			outcomes[0].Kind != contract.OutcomeRequestRejected || outcomes[0].Code != "t-code" || string(outcomes[0].Raw) != `{"error":"key refused"}` {
			t.Fatalf("status %d, started %d, outcomes %+v, stream errors %+v", rec.Code, started, outcomes, streamErrs)
		}
		if f.count(SlotEngine, "", EventAccountFail) != 0 {
			t.Fatalf("counts %v", f.g.Counts())
		}
	})
}

func TestDirectKeyRateLimitCarriesTheUpstreamsRetryAfter(t *testing.T) {
	limited := func() *contract.Failure {
		return &contract.Failure{Category: contract.Transient, Status: http.StatusTooManyRequests, RetryAfter: 7 * time.Second, Message: "slow down"}
	}
	t.Run("with its own key", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, sendErr(limited()))
			defer f.stop()
			rec := f.serveReq(f.directReq("m", false))
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "7" {
				t.Fatalf("status %d, Retry-After %q; want 503 and 7", rec.Code, rec.Header().Get("Retry-After"))
			}
			outcomes, _, _, _, _ := f.in.written()
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted, RetryAfter: 7 * time.Second}
			if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
				t.Fatalf("outcome %+v, want %+v", outcomes, want)
			}
			if f.count(SlotEngine, "", EventAccountFail) != 0 {
				t.Fatalf("counts %v", f.g.Counts())
			}
			if n := f.j.count("up.Send"); n != 3 {
				t.Fatalf("%d sends, want 3 (the first and two retries)", n)
			}
		})
	})
	t.Run("ordinary call, for contrast", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withDirect, sendErr(limited()))
			defer f.stop()
			rec := f.serve(false)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("status %d, Retry-After %q; want 503 and none", rec.Code, rec.Header().Get("Retry-After"))
			}
		})
	})
}

func TestDirectKeyTranslationFailureIsExhausted(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*fx)
	}{
		{"the request cannot be translated", func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoUp})
			f.translator = &fakeTranslator{f: f, reqErr: errors.New("cannot express")}
			f.accounts[1].Adapter = "up2"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, tc.mod)
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status %d, want 503", rec.Code)
				}
				outcomes, _, _, _, _ := f.in.written()
				want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
				if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
					t.Fatalf("outcome %+v, want %+v (no upstream error body goes back)", outcomes, want)
				}
				if n := f.count(SlotEngine, "", EventDirectKeyTranslationFailed); n != 1 {
					t.Fatalf("counted %d times, want 1", n)
				}
				if logs := f.logs.String(); !strings.Contains(logs, "template account is probably set up wrong") || !strings.Contains(logs, `"account":"t1"`) {
					t.Fatalf("the log has no warning that names the template account:\n%s", logs)
				}
				if f.count(SlotEngine, "", EventAccountFail) != 0 {
					t.Fatalf("counts %v", f.g.Counts())
				}
			})
		})
	}
}

func TestOrdinaryCallNeverUsesATemplateAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, func(f *fx) { f.accounts = f.accounts[1:] })
		defer f.stop()
		rec := f.serve(false)
		if rec.Code != http.StatusServiceUnavailable || f.j.count("up.Send") != 0 {
			t.Fatalf("status %d, journal %v; want 503 and nothing sent", rec.Code, f.j.all())
		}
		outcomes, _, _, _, _ := f.in.written()
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
		if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
			t.Fatalf("outcome %+v, want %+v", outcomes, want)
		}
	})
}

func TestDirectKeyIsNotInTheLogs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refuse := false
		f := newFx(t, withMeter("m1"), withDirect, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				if refuse {
					return contract.Reply{}, rejectedFailure(http.StatusUnauthorized)
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		defer f.stop()
		var recs []*httptest.ResponseRecorder
		recs = append(recs, f.serveReq(f.directReq("m", false)))
		refuse = true
		recs = append(recs, f.serveReq(f.directReq("m", false)))

		f.auth.caller.DirectKey = false
		recs = append(recs, f.serveReq(f.directReq("m", false)))
		if recs[0].Code != http.StatusOK || recs[1].Code != http.StatusUnauthorized || recs[2].Code != http.StatusForbidden {
			t.Fatalf("statuses %d %d %d, want 200 401 403", recs[0].Code, recs[1].Code, recs[2].Code)
		}

		logs := f.logs.String()
		if logs == "" {
			t.Fatal("no log lines at all: the check would prove nothing")
		}
		outcomes, streamErrs, events, results, _ := f.in.written()
		everything := []string{
			logs, fmt.Sprintf("%+v", f.records()), fmt.Sprintf("%+v", outcomes), fmt.Sprintf("%+v", streamErrs),
			fmt.Sprintf("%+v", events), fmt.Sprintf("%+v", results), fmt.Sprintf("%+v", f.g.Counts()),
		}
		for _, rec := range recs {
			everything = append(everything, rec.Body.String(), fmt.Sprint(rec.Header()))
		}
		for i, text := range everything {
			if strings.Contains(text, upKey) {
				t.Errorf("the upstream key is in text %d: %.200s", i, text)
			}
		}
	})
}

func TestDirectKeyNeverFallsBackToThePool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "ghost", proto: protoIn})
			f.accounts[1].Adapter = "ghost"
		})
		defer f.stop()
		f.dropPlugin("up-ghost")

		rec := f.serveReq(f.directReq("m", false))
		if rec.Code != http.StatusServiceUnavailable || f.j.count("up.Send") != 0 {
			t.Fatalf("status %d, journal %v; want 503 and nothing sent", rec.Code, f.j.all())
		}
		if n := f.count(SlotEngine, "", EventAdapterMissing); n != 1 {
			t.Fatalf("the skip was counted %d times, want 1", n)
		}

		if rec := f.serve(false); rec.Code != http.StatusOK || f.j.count("up.Send") != 1 {
			t.Fatalf("ordinary call: %d, journal %v", rec.Code, f.j.all())
		}
	})
}
