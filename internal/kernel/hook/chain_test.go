package hook_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func cnt(g *hook.Guard, slot, plugin, event string) uint64 {
	return g.Counts()[hook.Key{Slot: slot, PluginID: plugin, Event: event}]
}

func newScope(t *testing.T) *hook.CallScope {
	t.Helper()
	s := hook.NewCallScope(t.Context(), zeroTime)
	t.Cleanup(s.End)
	return s
}

type fakeAuth struct {
	v      contract.AuthVerdict
	err    error
	panics bool
	asked  int
}

func (a *fakeAuth) Authenticate(context.Context, *contract.Envelope) (contract.AuthVerdict, error) {
	a.asked++
	if a.panics {
		panic("auth")
	}
	return a.v, a.err
}

func auths(as ...*fakeAuth) []hook.Part[contract.Auth] {
	out := make([]hook.Part[contract.Auth], len(as))
	for i, a := range as {
		out[i] = hook.Part[contract.Auth]{PluginID: string(rune('a' + i)), Impl: a}
	}
	return out
}

func TestAuthGate(t *testing.T) {
	alice := &contract.Caller{KeyID: "alice"}
	unknown := func() *fakeAuth { return &fakeAuth{} }
	refuse := func(status int) *fakeAuth {
		return &fakeAuth{v: contract.AuthVerdict{Reject: &contract.Reject{Status: status}}}
	}
	cases := []struct {
		name       string
		first      *fakeAuth
		second     *fakeAuth
		want       hook.VerdictKind
		status     int
		event      string
		secondAsks int
	}{
		{"first knows", &fakeAuth{v: contract.AuthVerdict{Caller: alice}}, unknown(), hook.VerdictOK, 0, "", 0},
		{"second refuses", unknown(), refuse(402), hook.VerdictRefused, 402, "", 1},
		{"refusal without status", unknown(), refuse(0), hook.VerdictRefused, 403, "", 1},
		{"refusal with 200", unknown(), refuse(200), hook.VerdictRefused, 403, hook.EventRefusalStatus, 1},
		{"none knows", unknown(), unknown(), hook.VerdictRefused, 401, "", 1},
		{"both set", unknown(), &fakeAuth{v: contract.AuthVerdict{Caller: alice, Reject: &contract.Reject{}}}, hook.VerdictInternal, 500, hook.EventInternal, 1},
		{"error", unknown(), &fakeAuth{err: errPlain}, hook.VerdictInternal, 500, hook.EventInternal, 1},
		{"panic", unknown(), &fakeAuth{panics: true}, hook.VerdictInternal, 500, hook.EventInternal, 1},

		{"a failure", unknown(), &fakeAuth{err: failure(contract.Transient)}, hook.VerdictInternal, 500, hook.EventInternal, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			caller, v := g.Authenticate(newScope(t), auths(c.first, c.second), &contract.Envelope{})
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v (%v)", v.Kind, c.want, v.Err)
			}
			if c.want == hook.VerdictOK {
				if caller != alice {
					t.Errorf("caller %+v, want alice", caller)
				}
			} else if c.status != 0 {
				o, ok := v.Outcome()
				if !ok || o.StatusCode() != c.status {
					t.Errorf("status %d (%v), want %d", o.StatusCode(), ok, c.status)
				}
			}
			if c.second.asked != c.secondAsks {
				t.Errorf("second asked %d times, want %d", c.second.asked, c.secondAsks)
			}
			for _, e := range []string{hook.EventRefusalStatus, hook.EventInternal} {
				want := uint64(0)
				if e == c.event {
					want = 1
				}
				if got := cnt(g, hook.SlotAuth, "b", e); got != want {
					t.Errorf("%s counted %d, want %d", e, got, want)
				}
			}
		})
	}
}

func manyTags(n int) map[string]string {
	m := make(map[string]string, n)
	for i := range n {
		m[fmt.Sprintf("k%d", i)] = "v"
	}
	return m
}

func TestOnlyTheAcceptingPluginSetsTheScope(t *testing.T) {
	caller := &contract.Caller{KeyID: "key-1"}
	abstains := &fakeAuth{v: contract.AuthVerdict{AllowedAccounts: []string{"a1"}, AllowedModels: []string{}}}
	unrestricted := &fakeAuth{v: contract.AuthVerdict{Caller: caller}}
	narrow := &fakeAuth{v: contract.AuthVerdict{Caller: caller, AllowedAccounts: []string{"s1"}, AllowedModels: []string{"m"}}}
	empty := &fakeAuth{v: contract.AuthVerdict{Caller: caller, AllowedAccounts: []string{}, AllowedModels: []string{}}}
	refuses := &fakeAuth{v: contract.AuthVerdict{Reject: &contract.Reject{Status: 403}, AllowedAccounts: []string{"s1"}}}
	for name, tc := range map[string]struct {
		chain            []*fakeAuth
		kind             hook.VerdictKind
		accounts, models []string
	}{
		"an abstaining plugin leaves no limit behind": {[]*fakeAuth{abstains, unrestricted}, hook.VerdictOK, nil, nil},
		"the accepting plugin decides":                {[]*fakeAuth{abstains, narrow}, hook.VerdictOK, []string{"s1"}, []string{"m"}},
		"an empty set stays an empty set":             {[]*fakeAuth{empty}, hook.VerdictOK, []string{}, []string{}},
		"later plugins are not asked":                 {[]*fakeAuth{unrestricted, narrow}, hook.VerdictOK, nil, nil},
		"a refusal carries no scope":                  {[]*fakeAuth{refuses, narrow}, hook.VerdictRefused, nil, nil},
	} {
		g, _ := newGuard()
		_, v := g.Authenticate(newScope(t), auths(tc.chain...), &contract.Envelope{})
		if v.Kind != tc.kind || !reflect.DeepEqual(v.AllowedAccounts, tc.accounts) || !reflect.DeepEqual(v.AllowedModels, tc.models) {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func TestAuthTagsAreChecked(t *testing.T) {
	cases := []struct {
		name string
		v    contract.AuthVerdict
		want hook.VerdictKind
	}{
		{"no tags", contract.AuthVerdict{Caller: &contract.Caller{KeyID: "k"}}, hook.VerdictOK},
		{"valid tags", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"project": "p1", "team.a-b_c": "x"}}}, hook.VerdictOK},
		{"50 tags", contract.AuthVerdict{Caller: &contract.Caller{Tags: manyTags(50)}}, hook.VerdictOK},
		{"51 tags", contract.AuthVerdict{Caller: &contract.Caller{Tags: manyTags(51)}}, hook.VerdictInternal},
		{"a key with a space", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"my project": "p1"}}}, hook.VerdictInternal},
		{"an empty key", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"": "p1"}}}, hook.VerdictInternal},
		{"a value of 513 characters", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"k": strings.Repeat("好", 513)}}}, hook.VerdictInternal},
		{"a value of 512 characters", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"k": strings.Repeat("好", 512)}}}, hook.VerdictOK},
		{"project none", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"project": "none"}}}, hook.VerdictInternal},
		{"project with the personal prefix", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"project": "~x"}}}, hook.VerdictOK},
		{"another tag valued none", contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"team": "none"}}}, hook.VerdictOK},

		{"a caller and a refusal, bad tags", contract.AuthVerdict{Caller: &contract.Caller{Tags: manyTags(51)}, Reject: &contract.Reject{Status: 403}}, hook.VerdictInternal},

		{"a refusal", contract.AuthVerdict{Reject: &contract.Reject{Status: 403}}, hook.VerdictRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, lb := newGuard()
			first, second := &fakeAuth{}, &fakeAuth{v: c.v}
			caller, v := g.Authenticate(newScope(t), auths(first, second), &contract.Envelope{})
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v (%v)", v.Kind, c.want, v.Err)
			}
			internal := c.want == hook.VerdictInternal
			if internal {
				if o, ok := v.Outcome(); !ok || o.StatusCode() != 500 {
					t.Errorf("status %d (%v), want 500", o.StatusCode(), ok)
				}
				if caller != nil {
					t.Errorf("caller %+v given with an internal error", caller)
				}
			} else if c.want == hook.VerdictOK && caller != c.v.Caller {
				t.Errorf("caller %+v, want the plugin's own", caller)
			}

			for plugin, want := range map[string]uint64{"a": 0, "b": map[bool]uint64{true: 1}[internal]} {
				if got := cnt(g, hook.SlotAuth, plugin, hook.EventInternal); got != want {
					t.Errorf("internal counted %d under plugin %s, want %d", got, plugin, want)
				}
			}
			if internal != strings.Contains(lb.String(), `"plugin":"b"`) {
				t.Errorf("log names plugin b: %v, want %v: %s", !internal, internal, lb.String())
			}
		})
	}

	g, lb := newGuard()
	bad := &fakeAuth{v: contract.AuthVerdict{Caller: &contract.Caller{Tags: map[string]string{"my project": "value-not-for-the-log"}}}}
	_, v := g.Authenticate(newScope(t), auths(bad), &contract.Envelope{})
	if v.Err == nil || !strings.Contains(v.Err.Error(), "invalid tags") || !strings.Contains(v.Err.Error(), `"my project"`) {
		t.Errorf("error %v, want it to say invalid tags and name the key", v.Err)
	}
	if !strings.Contains(lb.String(), "invalid caller tags") || strings.Contains(lb.String(), "value-not-for-the-log") {
		t.Errorf("log %s: want the reason, without the value", lb.String())
	}
}

type fakeRewrite struct {
	tag    string
	err    error
	panics bool
	got    []string
}

func (r *fakeRewrite) do(b []byte) ([]byte, error) {
	r.got = append(r.got, string(b))
	if r.panics {
		panic("rewrite")
	}
	if r.err != nil {
		return nil, r.err
	}
	return append(slices.Clone(b), r.tag...), nil
}

func (r *fakeRewrite) RewriteRequest(_ context.Context, _ contract.RequestInfo, b []byte) ([]byte, error) {
	return r.do(b)
}

func (r *fakeRewrite) RewriteTry(_ context.Context, _ *contract.Call, _ contract.Target, b []byte) ([]byte, error) {
	return r.do(b)
}

func TestRewriteChains(t *testing.T) {
	reject := &contract.Reject{Status: 400}
	cases := []struct {
		name     string
		second   *fakeRewrite
		try      bool
		want     hook.VerdictKind
		body     string
		thirdGot string
		failOpen uint64
	}{
		{"request: in turn", &fakeRewrite{tag: "b"}, false, hook.VerdictOK, "xabc", "xab", 0},
		{"request: refusal", &fakeRewrite{err: reject}, false, hook.VerdictRefused, "xa", "", 0},
		{"request: error skips", &fakeRewrite{err: errPlain}, false, hook.VerdictOK, "xac", "xa", 1},
		{"request: panic skips", &fakeRewrite{panics: true}, false, hook.VerdictOK, "xac", "xa", 1},
		{"request: refusal in an internal error skips", &fakeRewrite{err: &contract.InternalError{Err: reject}}, false, hook.VerdictOK, "xac", "xa", 1},
		{"try: in turn", &fakeRewrite{tag: "b"}, true, hook.VerdictOK, "xabc", "xab", 0},
		{"try: refusal skips", &fakeRewrite{err: reject}, true, hook.VerdictOK, "xac", "xa", 1},
		{"try: error skips", &fakeRewrite{err: errPlain}, true, hook.VerdictOK, "xac", "xa", 1},
		{"try: panic skips", &fakeRewrite{panics: true}, true, hook.VerdictOK, "xac", "xa", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			scope := newScope(t)
			first, third := &fakeRewrite{tag: "a"}, &fakeRewrite{tag: "c"}
			var (
				body []byte
				v    hook.Verdict
			)
			if c.try {
				a := scope.NewAttempt()
				defer a.End()
				parts := []hook.Part[contract.TryRewriter]{{PluginID: "a", Impl: first}, {PluginID: "b", Impl: c.second}, {PluginID: "c", Impl: third}}
				body, v = g.RewriteTry(a, parts, &contract.Call{}, contract.Target{}, []byte("x"))
			} else {
				parts := []hook.Part[contract.RequestRewriter]{{PluginID: "a", Impl: first}, {PluginID: "b", Impl: c.second}, {PluginID: "c", Impl: third}}
				body, v = g.RewriteRequest(scope, parts, contract.RequestInfo{}, []byte("x"))
			}
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v (%v)", v.Kind, c.want, v.Err)
			}
			if c.want == hook.VerdictOK && string(body) != c.body {
				t.Errorf("body %q, want %q", body, c.body)
			}
			if c.want == hook.VerdictRefused {
				if o, _ := v.Outcome(); o.StatusCode() != 400 {
					t.Errorf("status %d, want 400", o.StatusCode())
				}
			}
			var thirdGot string
			if len(third.got) > 0 {
				thirdGot = third.got[0]
			}
			if thirdGot != c.thirdGot {
				t.Errorf("third got %q, want %q", thirdGot, c.thirdGot)
			}
			if got := cnt(g, hook.SlotTransform, "b", hook.EventFailOpen); got != c.failOpen {
				t.Errorf("fail_open %d, want %d", got, c.failOpen)
			}
		})
	}
}

func TestRequestRewriteAfterStop(t *testing.T) {
	g, _ := newGuard()
	scope := newScope(t)
	scope.StopRetryBudget()
	parts := []hook.Part[contract.RequestRewriter]{{PluginID: "a", Impl: &fakeRewrite{err: errPlain}}}
	if _, v := g.RewriteRequest(scope, parts, contract.RequestInfo{}, nil); v.Kind != hook.VerdictStopped || v.Reason != contract.StopRetryBudget {
		t.Fatalf("verdict %v %q, want stopped by the retry budget", v.Kind, v.Reason)
	}
}

type fakeStrategy struct {
	order  []int
	err    error
	panics bool
}

func (s fakeStrategy) Order(context.Context, *contract.Call, []contract.Candidate) ([]int, error) {
	if s.panics {
		panic("order")
	}
	return s.order, s.err
}

func TestStrategyFailsOpen(t *testing.T) {
	cands := make([]contract.Candidate, 3)
	cases := []struct {
		name  string
		s     fakeStrategy
		want  []int
		count uint64
	}{
		{"a permutation", fakeStrategy{order: []int{2, 0, 1}}, []int{2, 0, 1}, 0},
		{"not a permutation", fakeStrategy{order: []int{0, 0, 1}}, []int{0, 1, 2}, 1},
		{"too short", fakeStrategy{order: []int{1}}, []int{0, 1, 2}, 1},
		{"error", fakeStrategy{err: errPlain}, []int{0, 1, 2}, 1},
		{"panic", fakeStrategy{panics: true}, []int{0, 1, 2}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			got := g.Order(newScope(t), hook.Part[contract.Strategy]{PluginID: "s", Impl: c.s}, &contract.Call{}, cands)
			if !slices.Equal(got, c.want) {
				t.Errorf("order %v, want %v", got, c.want)
			}
			if n := cnt(g, hook.SlotStrategy, "s", hook.EventFailOpen); n != c.count {
				t.Errorf("fail_open %d, want %d", n, c.count)
			}
		})
	}
}
