package contract_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func keyTexts(env contract.Envelope) []string {
	out := make([]string, 0, len(env.Keys))
	for _, k := range env.Keys {
		out = append(out, string(k.Reveal()))
	}
	return out
}

func TestEnvelopeKeysInOrderOnceAndNeverEmpty(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		auth   string
		apiKey string
		want   []string
	}{
		{"both places, in order", "Bearer tok-aaa", "tok-bbb", []string{"tok-aaa", "tok-bbb"}},
		{"the same key in both", "Bearer tok-aaa", "tok-aaa", []string{"tok-aaa"}},
		{"an empty bearer token is passed over", "Bearer ", "tok-bbb", []string{"tok-bbb"}},
		{"one place", "", "tok-bbb", []string{"tok-bbb"}},
		{"none", "", "", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := bareRequest(t)
			if tc.auth != "" {
				r.Header.Set("Authorization", tc.auth)
			}
			if tc.apiKey != "" {
				r.Header.Set("X-Api-Key", tc.apiKey)
			}
			env, err := (&streamIngress{kind: "k"}).Receive(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			if got := keyTexts(env); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("Keys = %v, want %v", got, tc.want)
			}
		})
	}
}

func bareRequest(t *testing.T) *http.Request {
	t.Helper()
	return post(t, `{"model":"m","prompt":"p"}`, "")
}

func TestEnvelopeHeaderHasNoCredentialAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	r := post(t, `{"model":"m","prompt":"p"}`, "tok-aaa",
		"X-Api-Key", "tok-bbb", contract.HeaderKey, "tok-ccc",
		"X-Session-Id", "s-9", contract.HeaderProject, "p1")
	env, err := (&streamIngress{kind: "k"}).Receive(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Authorization", "X-Api-Key", contract.HeaderKey} {
		if v := env.Header.Values(name); len(v) != 0 {
			t.Errorf("the envelope's header still has %s: %v", name, v)
		}
	}
	if got := env.Header.Get("X-Session-Id"); got != "s-9" {
		t.Errorf("X-Session-Id = %q, want s-9", got)
	}
	if got := env.Header.Get(contract.HeaderProject); got != "p1" {
		t.Errorf("%s = %q, want p1", contract.HeaderProject, got)
	}
	for _, key := range []string{"tok-aaa", "tok-bbb", "tok-ccc"} {
		if shown := fmt.Sprintf("%v %+v %#v", env, env, env); strings.Contains(shown, key) {
			t.Errorf("printing the envelope shows %s: %s", key, shown)
		}
	}
	if r.Header.Get("Authorization") == "" {
		t.Error("cleaning the envelope's header changed the request's")
	}
}

func TestDecodeReadsTheSessionFromTheEnvelopeHeader(t *testing.T) {
	t.Parallel()
	in := &streamIngress{}
	env := &contract.Envelope{Header: http.Header{"X-Session-Id": {"s-9"}}}
	dec, err := in.Decode(t.Context(), env, []byte(`{"model":"m","prompt":"p"}`))
	if err != nil || dec.Session != "s-9" {
		t.Errorf("Decode = %+v, %v; want session s-9 from the header", dec, err)
	}
	dec, err = in.Decode(t.Context(), env, []byte(`{"model":"m","prompt":"p","session":"s-body"}`))
	if err != nil || dec.Session != "s-body" {
		t.Errorf("Decode = %+v, %v; want session s-body from the body", dec, err)
	}
}

func TestSeveralKeysThroughTheMiniEngine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		bearer     string
		apiKey     string
		wantKind   contract.OutcomeKind
		wantStatus int
	}{
		{"a stale token beside the right key", "stale-token", "caller-key", contract.OutcomeSuccess, 200},
		{"the right key in Authorization alone", "caller-key", "", contract.OutcomeSuccess, 200},
		{"the same key in both places", "caller-key", "caller-key", contract.OutcomeSuccess, 200},
		{"the first known key gives the identity: broke", "broke-key", "caller-key", contract.OutcomeRefused, 402},
		{"the first known key gives the identity: lab", "caller-key", "broke-key", contract.OutcomeSuccess, 200},
		{"no key is known", "stale-token", "other-token", contract.OutcomeRefused, 401},
		{"a revoked key beside a known one, first", "revoked-x", "caller-key", contract.OutcomeRefused, 401},
		{"a revoked key beside a known one, second", "caller-key", "revoked-x", contract.OutcomeRefused, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var kv []string
			if tc.apiKey != "" {
				kv = []string{"X-Api-Key", tc.apiKey}
			}
			out := streamKernel().serve(t, post(t, `{"model":"m","prompt":"p"}`, tc.bearer, kv...))
			if out.outcome.Kind != tc.wantKind || out.w.Code != tc.wantStatus {
				t.Errorf("outcome %s, code %d; want %s, %d", out.outcome.Kind, out.w.Code, tc.wantKind, tc.wantStatus)
			}
		})
	}
}
