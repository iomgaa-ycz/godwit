package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type fakeStore struct {
	state contract.State

	onSave func(n int) error

	mu    sync.Mutex
	loads int
	saves []contract.State
}

func (s *fakeStore) Load(context.Context) (contract.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	return s.state, nil
}

func (s *fakeStore) Save(_ context.Context, st contract.State) error {
	s.mu.Lock()
	n := len(s.saves)
	s.saves = append(s.saves, st)
	fn := s.onSave
	s.mu.Unlock()
	if fn != nil {
		return fn(n)
	}
	return nil
}

func (s *fakeStore) loadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

func (s *fakeStore) saveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.saves)
}

func (s *fakeStore) saved(i int) contract.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves[i]
}

func (f *fx) trackedPlugin(id string) contract.Manifest {
	return plugin(id, func(c contract.Ctx) error {
		var cfg string
		if err := json.Unmarshal(c.Config(), &cfg); err != nil {
			return err //nolint:wrapcheck
		}
		c.OnDispose(func() { f.j.add("dispose:" + id + ":" + cfg) })
		if cfg == "bad" {
			return errors.New("the plugin " + id + " is told to fail")
		}
		return nil
	})
}

func withConfig(entries []pluginrt.Entry, pairs ...string) []pluginrt.Entry {
	out := slices.Clone(entries)
	for i := 0; i < len(pairs); i += 2 {
		j := slices.IndexFunc(out, func(e pluginrt.Entry) bool { return e.ID == pairs[i] })
		if j < 0 {
			out = append(out, pluginrt.Entry{ID: pairs[i]})
			j = len(out) - 1
		}
		out[j].Config = json.RawMessage(strconv.Quote(pairs[i+1]))
	}
	return out
}

func withoutEntry(entries []pluginrt.Entry, id string) []pluginrt.Entry {
	return slices.DeleteFunc(slices.Clone(entries), func(e pluginrt.Entry) bool { return e.ID == id })
}

func (f *fx) setGen() uint64 {
	set, release := f.rt.Acquire()
	defer release()
	return set.Gen()
}

func (f *fx) startSaver() {
	f.t.Helper()
	f.saver.Start()
	f.t.Cleanup(func() {
		if err := f.saver.Final(); err != nil {
			f.t.Errorf("the last write: %v", err)
		}
	})
}

func (f *fx) accountIDs() []string {
	var ids []string
	for _, a := range f.acct.Accounts() {
		ids = append(ids, a.ID)
	}
	return ids
}

func withStores(first string, stores map[string]*fakeStore) func(*fx) {
	return func(f *fx) {
		f.stores, f.storeCfg = stores, first
		f.opts.AllowMemoryOnlyState = false
	}
}

func withTracked(ids ...string) func(*fx) { return func(f *fx) { f.tracked = ids } }

func TestReloadRefuses(t *testing.T) {
	diskFull := func(int) error { return errors.New("disk is full") }
	cases := []struct {
		name   string
		mods   []func(*fx)
		change func(f *fx) Change

		after func(f *fx)
		want  []string

		disposed []string
	}{
		{
			name:   "no auth plugin",
			change: func(f *fx) Change { return ReplaceConfig(withoutEntry(f.entries, "auth"), f.opts) },
			want:   []string{"step 2", "no auth plugin"},
		},
		{
			name:   "no ingress plugin",
			change: func(f *fx) Change { return ReplaceConfig(withoutEntry(f.entries, "ingress"), f.opts) },
			want:   []string{"step 2", "no ingress plugin"},
		},
		{
			name: "a plugin that had no instance fails to apply",
			mods: []func(*fx){withTracked("t1"), func(f *fx) { f.spare = []string{"t3"} }},
			change: func(f *fx) Change {
				return ReplaceConfig(withConfig(f.entries, "t1", "ok2", "t3", "bad"), f.opts)
			},
			want:     []string{"step 2", `plugin "t3" is failed`},
			disposed: []string{"dispose:t1:ok2"},
		},
		{
			name: "a plugin with an instance fails to apply the new configuration and rolls back",
			mods: []func(*fx){withTracked("t1", "t2")},
			change: func(f *fx) Change {
				return ReplaceConfig(withConfig(f.entries, "t1", "ok2", "t2", "bad"), f.opts)
			},
			want:     []string{"step 2", `plugin "t2" rolled back`},
			disposed: []string{"dispose:t1:ok2"},
		},
		{
			name: "the store plugin cannot apply its new directory and rolls back",
			mods: []func(*fx){withTracked("t1"), withStores("s1", map[string]*fakeStore{"s1": {}})},
			change: func(f *fx) Change {
				return ReplaceConfig(withConfig(f.entries, "t1", "ok2", "store", "no-such-dir"), f.opts)
			},
			want:     []string{"step 2", `plugin "store" rolled back`},
			disposed: []string{"dispose:t1:ok2"},
		},
		{
			name: "ParseAccount fails for an account",
			mods: []func(*fx){withTracked("t1")},
			change: func(f *fx) Change {
				f.ups[0].parseErr = errors.New("the settings are wrong")
				return ReplaceConfig(withConfig(f.entries, "t1", "ok2"), f.opts)
			},
			after:    func(f *fx) { f.ups[0].parseErr = nil },
			want:     []string{"step 3", `account "a1"`, "the settings are wrong"},
			disposed: []string{"dispose:t1:ok2"},
		},
		{
			name: "an adapter that an account uses is removed",
			mods: []func(*fx){withTracked("t1")},
			change: func(f *fx) Change {
				return ReplaceConfig(withoutEntry(withConfig(f.entries, "t1", "ok2"), "up-up"), f.opts)
			},
			want:     []string{"step 3", `account "a1"`, `adapter "up" is not in the plugin set`},
			disposed: []string{"dispose:t1:ok2"},
		},
		{
			name:   "no store plugin and no switch",
			change: func(f *fx) Change { return ReplaceConfig(f.entries, Options{}) },
			want:   []string{"step 2", "allow_memory_only_state"},
		},
		{
			name:   "a store plugin and the switch",
			mods:   []func(*fx){withStores("s1", map[string]*fakeStore{"s1": {}})},
			change: func(f *fx) Change { return ReplaceConfig(f.entries, Options{AllowMemoryOnlyState: true}) },
			want:   []string{"step 2", "contradict"},
		},
		{
			name: "the new store plugin instance cannot take the state",
			mods: []func(*fx){
				withTracked("t1"),
				withStores("s1", map[string]*fakeStore{"s1": {}, "s2": {onSave: diskFull}}),
			},
			change: func(f *fx) Change {
				return ReplaceConfig(withConfig(f.entries, "t1", "ok2", "store", "s2"), f.opts)
			},
			want:     []string{"step 4", "save the state into the new store plugin", "disk is full"},
			disposed: []string{"dispose:t1:ok2", "dispose:store:s2"},
		},

		{
			name: "a strategy no plugin registers",
			mods: []func(*fx){withStrategies("s1")},
			change: func(f *fx) Change {
				opts := f.opts
				opts.Models = map[string]ModelPolicy{"m": {Strategy: "s2"}}
				return ReplaceConfig(f.entries, opts)
			},
			want: []string{"step 2", `model "m"`, `strategy "s2"`},
		},
		{
			name:   "the plugin of a strategy a model names is taken out",
			mods:   []func(*fx){withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinityTurn}})},
			change: func(f *fx) Change { return ReplaceConfig(withoutEntry(f.entries, "strategy-s1"), f.opts) },
			want:   []string{"step 2", `model "m"`, `strategy "s1"`},
		},
		{
			name:   "an account to remove that is not in force",
			change: func(*fx) Change { return RemoveAccount("nobody") },
			want:   []string{`account "nobody" is not in force`},
		},
		{
			name:   "no change",
			change: func(*fx) Change { return Change{} },
			want:   []string{"no change given"},
		},
	}

	running := []string{"dispose:t1:ok", "dispose:t2:ok", "dispose:kind:v1", "dispose:store:s1"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mods...)
				defer f.stop()
				ctx := context.Background()
				gen := f.setGen()
				entries := slices.Clone(f.eng.entries)
				opts := *f.eng.opts.Load()
				accts := f.accountIDs()

				err := f.eng.Reload(ctx, tc.change(f))
				if err == nil {
					t.Fatal("Reload took the change, want it refused")
				}
				for _, w := range tc.want {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("the error lacks %q: %v", w, err)
					}
				}
				synctest.Wait()
				for _, d := range tc.disposed {
					if f.j.count(d) != 1 {
						t.Errorf("%q is in the journal %d times, want 1 (the refused configuration's instance is cleaned up)\n%v", d, f.j.count(d), f.j.all())
					}
				}
				for _, d := range running {
					if f.j.count(d) != 0 {
						t.Errorf("%q is in the journal: an instance that was running was cleaned up\n%v", d, f.j.all())
					}
				}
				if g := f.setGen(); g != gen {
					t.Errorf("the plugin set is generation %d, want %d", g, gen)
				}
				if !slices.EqualFunc(f.eng.entries, entries, func(x, y pluginrt.Entry) bool { return x.ID == y.ID && string(x.Config) == string(y.Config) }) ||
					!reflect.DeepEqual(*f.eng.opts.Load(), opts) || !slices.Equal(f.accountIDs(), accts) {
					t.Errorf("the configuration in force changed: entries %v, switches %+v, accounts %v", f.eng.entries, *f.eng.opts.Load(), f.accountIDs())
				}

				sent := f.j.count("up.Send")
				if rec := f.serve(false); rec.Code != 200 || f.j.count("up.Send") != sent+1 {
					t.Errorf("a call after the refusal: status %d, journal %v", rec.Code, f.j.all())
				}

				if tc.after != nil {
					tc.after(f)
				}
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, f.opts)); err != nil {
					t.Errorf("a Reload that changes nothing after the refusal: %v", err)
				}
			})
		})
	}
}

func TestReloadAppliesChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var v2 *fakeUpstream
		f := newFx(t, func(f *fx) {
			v2 = &fakeUpstream{f: f, name: "up", proto: protoIn}
			v2.send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Result: &contract.Result{Raw: []byte("hello-v2"), Protocol: protoIn, Payload: "hello-v2", Usage: use(3, 5)}}, nil
			}
			f.upVariants = map[string]*fakeUpstream{"v2": v2}
		})
		defer f.stop()
		ctx := context.Background()
		reload := func(c Change) {
			t.Helper()
			if err := f.eng.Reload(ctx, c); err != nil {
				t.Fatalf("Reload %s: %v", c, err)
			}
		}
		body := func() string { return f.serve(false).Body.String() }
		generation := func(id string) uint64 {
			cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
			for _, c := range cands {
				if c.Account.ID == id {
					return c.Generation
				}
			}
			t.Fatalf("account %q is not a candidate", id)
			return 0
		}

		if got := body(); got != "hello" {
			t.Fatalf("before the Reload the call got %q, want the first adapter's answer", got)
		}
		reload(ReplaceConfig(withConfig(f.entries, "up-up", "v2"), f.opts))
		if got := body(); got != "hello-v2" {
			t.Errorf("after the adapter's configuration changed the call got %q, want the new instance's answer", got)
		}
		if len(v2.parsed) != 1 {
			t.Errorf("the new adapter instance parsed %d accounts' settings, want 1", len(v2.parsed))
		}

		reload(PutAccount(account.Account{ID: "a1-x", Adapter: "up", Models: []string{"m"}}))
		reload(PutAccount(account.Account{ID: "a0", Adapter: "up", Models: []string{"m"}}))
		if got, want := f.accountIDs(), []string{"a0", "a1-x", "a1"}; !slices.Equal(got, want) {
			t.Errorf("accounts %v, want %v: in the order of their file names", got, want)
		}
		gen := generation("a1")
		changed := f.acct.Accounts()[2]
		changed.Credential = contract.NewCredential([]byte("ck-new"))
		reload(PutAccount(changed))
		if got := f.acct.Accounts()[2]; string(got.Credential.Reveal()) != "ck-new" || got.ID != "a1" {
			t.Errorf("the account a1 is %+v, want the one with the new key", got.ID)
		}
		if after := generation("a1"); after != gen+1 {
			t.Errorf("a1's generation is %d, want %d: a new key is another account", after, gen+1)
		}
		reload(RemoveAccount("a1-x"))
		if got, want := f.accountIDs(), []string{"a0", "a1"}; !slices.Equal(got, want) {
			t.Errorf("accounts %v, want %v", got, want)
		}
		if strings.Contains(f.logs.String(), "ck-new") {
			t.Error("the new key is in the log")
		}
	})
}

func TestReloadSwitchesAreTakenWhenTheCallBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, replyWithHeader(upHeaders()))
		defer f.stop()
		reply := f.ups[0].send
		swapped := false
		f.ups[0].send = func(ctx context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if !swapped {
				swapped = true
				opts := f.opts
				opts.ForwardAllHeaders = true
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, opts)); err != nil {
					t.Errorf("Reload: %v", err)
				}
			}
			return reply(ctx, call, try)
		}

		first := f.serve(true)
		if first.Code != 200 {
			t.Fatalf("first call: status %d", first.Code)
		}
		wantHeaders(t, first.Result().Header, defaultHeaders, "X-Ratelimit-Remaining-Requests", "Set-Cookie")
		second := f.serve(true)
		if second.Code != 200 {
			t.Fatalf("second call: status %d", second.Code)
		}
		wantHeaders(t, second.Result().Header, allHeaders, "Set-Cookie")
	})
}

func TestConcurrentReloadsAreAllApplied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTracked("t1"))
		defer f.stop()
		ctx := context.Background()
		var wg sync.WaitGroup
		do := func(c Change) {
			defer wg.Done()
			if err := f.eng.Reload(ctx, c); err != nil {
				t.Errorf("Reload %s: %v", c, err)
			}
		}
		for i := range 8 {
			wg.Add(1)
			go do(PutAccount(account.Account{ID: fmt.Sprintf("n%d", i), Adapter: "up", Models: []string{"m"}}))
		}
		wg.Add(1)
		go do(ReplaceConfig(withConfig(f.entries, "t1", "ok2"), f.opts))
		wg.Wait()
		synctest.Wait()

		want := []string{"a1", "n0", "n1", "n2", "n3", "n4", "n5", "n6", "n7"}
		if got := f.accountIDs(); !slices.Equal(got, want) {
			t.Errorf("accounts %v, want %v", got, want)
		}
		if i := slices.IndexFunc(f.eng.entries, func(e pluginrt.Entry) bool { return e.ID == "t1" }); i < 0 || string(f.eng.entries[i].Config) != `"ok2"` {
			t.Errorf("the entries in force are %v, want t1 changed", f.eng.entries)
		}
		if f.j.count("dispose:t1:ok") != 1 || f.j.count("dispose:t1:ok2") != 0 {
			t.Errorf("the old t1 instance was cleaned up %d times and the new one %d times, want 1 and 0\n%v",
				f.j.count("dispose:t1:ok"), f.j.count("dispose:t1:ok2"), f.j.all())
		}
	})
}

func TestReloadDiscardsWhenItPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTracked("t1"), func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "plugin panicked"} }
		})
		defer f.stop()
		ctx := context.Background()
		f.ups[0].parsePanic = true
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			if err := f.eng.Reload(ctx, ReplaceConfig(withConfig(f.entries, "t1", "ok2"), f.opts)); err != nil {
				t.Errorf("Reload returned %v, want to panic", err)
			}
		}()
		if recovered == nil {
			t.Fatal("the panic did not go on")
		}
		synctest.Wait()
		if f.j.count("dispose:t1:ok2") != 1 {
			t.Errorf("the new t1 instance was cleaned up %d times, want 1\n%v", f.j.count("dispose:t1:ok2"), f.j.all())
		}
		f.ups[0].parsePanic = false
		if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, f.opts)); err != nil {
			t.Errorf("a Reload after the panic: %v", err)
		}
	})
}

type swapWorld struct {
	f      *fx
	s1, s2 *fakeStore
}

func newSwapWorld(t *testing.T, cool bool) *swapWorld {
	t.Helper()
	w := &swapWorld{s1: &fakeStore{}, s2: &fakeStore{}}
	w.s2.state = contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a1", Until: time.Now().Add(time.Hour)}}}
	w.f = newFx(t, withStores("s1", map[string]*fakeStore{"s1": w.s1, "s2": w.s2}), func(f *fx) {
		f.accounts = []account.Account{
			{ID: "a1", Adapter: "up", Models: []string{"m"}},
			{ID: "a2", Adapter: "up", Models: []string{"m"}},
		}
	})
	if cool {
		w.s2.onSave = func(n int) error {
			if n != 0 {
				return nil
			}
			return w.coolA2()
		}
	}
	return w
}

func (w *swapWorld) coolA2() error {
	cands, _ := w.f.acct.Candidates("m", time.Now(), nil, nil)
	for _, c := range cands {
		if c.Account.ID == "a2" {
			return w.f.acct.Fail("a2", c.Generation, "m", &contract.Failure{Category: contract.SourceDead}, true, time.Now()) //nolint:wrapcheck
		}
	}
	return errors.New("a2 is not a candidate")
}

func (w *swapWorld) swapStore() Change {
	return ReplaceConfig(withConfig(w.f.entries, "store", "s2"), w.f.opts)
}

func TestReloadSwapsStoreInstance(t *testing.T) {
	for _, cool := range []bool{true, false} {
		t.Run(fmt.Sprintf("cooldown written during the save=%t", cool), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newSwapWorld(t, cool)
				f := w.f
				defer f.stop()
				f.startSaver()
				ctx := context.Background()

				if err := f.eng.Reload(ctx, w.swapStore()); err != nil {
					t.Fatalf("Reload: %v", err)
				}
				if w.s2.saveCount() != 1 {
					t.Fatalf("the new instance was saved into %d times by the Reload, want 1", w.s2.saveCount())
				}
				if first := w.s2.saved(0); len(first.Cooldowns) != 0 {
					t.Errorf("the state saved into the new instance has cooldowns %+v, want none: the one of the attempt in flight came after", first.Cooldowns)
				}

				time.Sleep(3 * time.Second)
				synctest.Wait()
				if w.s2.saveCount() != 2 {
					t.Fatalf("the new instance was saved into %d times, want 2: the Reload's own and the one it asked for", w.s2.saveCount())
				}
				second := w.s2.saved(1).Cooldowns
				hasA2 := len(second) == 1 && second[0].AccountID == "a2" && second[0].Model == "m"
				if cool && !hasA2 {
					t.Errorf("the second save has cooldowns %+v, want a2's model cooldown that was written after the first", second)
				}
				if !cool && len(second) != 0 {
					t.Errorf("the second save has cooldowns %+v, want none", second)
				}
				if w.s1.saveCount() != 0 {
					t.Errorf("the old instance was saved into %d times, want none", w.s1.saveCount())
				}
				if w.s2.loadCount() != 0 {
					t.Errorf("the new instance was read %d times, want none", w.s2.loadCount())
				}
				cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
				if !slices.ContainsFunc(cands, func(c account.Candidate) bool { return c.Account.ID == "a1" }) {
					t.Error("a1 is cooling: the new instance's old state was read into the table")
				}
				if f.j.count("dispose:store:s1") != 1 || f.j.count("dispose:store:s2") != 0 {
					t.Errorf("store s1 cleaned up %d times, s2 %d times, want 1 and 0\n%v", f.j.count("dispose:store:s1"), f.j.count("dispose:store:s2"), f.j.all())
				}

				before := w.s2.saveCount()
				if err := f.eng.Reload(ctx, PutAccount(account.Account{ID: "a3", Adapter: "up", Models: []string{"m"}})); err != nil {
					t.Fatalf("Reload of an account: %v", err)
				}
				if w.s2.saveCount() != before {
					t.Errorf("the store was saved into by a Reload that did not change it")
				}
			})
		})
	}
}

func TestReloadStoreSaveNeverReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newSwapWorld(t, false)
		f := w.f
		defer f.stop()
		release := make(chan struct{})
		w.s2.onSave = func(int) error {
			<-release
			return nil
		}
		f.startSaver()
		ctx := context.Background()

		start := time.Now()
		err := f.eng.Reload(ctx, w.swapStore())
		if err == nil || !strings.Contains(err.Error(), "step 4") || !strings.Contains(err.Error(), "has not returned") {
			t.Fatalf("Reload returned %v, want the refusal of step 4 for a Save that has not returned", err)
		}
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("the Reload took %v, want the 10 seconds of the limit", took)
		}
		synctest.Wait()
		if f.j.count("dispose:store:s2") != 0 {
			t.Fatalf("the new instance was cleaned up while the Save is in its code\n%v", f.j.all())
		}
		if f.j.count("dispose:store:s1") != 0 {
			t.Errorf("the old store was cleaned up: the Reload was refused\n%v", f.j.all())
		}

		if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, f.opts)); err != nil {
			t.Errorf("a Reload after the refusal: %v", err)
		}

		if err := w.coolA2(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(13 * time.Second)
		waits := 0
		for _, m := range f.logged("ERROR") {
			if msg, _ := m["msg"].(string); strings.Contains(msg, "is waiting for the Save before it") {
				waits++
			}
		}
		if n := f.count(hook.SlotStore, "store", persist.EventSaveLockWait); waits != 1 || n != 1 {
			t.Errorf("%d error lines and %d counts of a write waiting for the Save, want 1 and 1", waits, n)
		}
		if w.s1.saveCount() != 0 {
			t.Errorf("a write went to the old store while the Save held the lock")
		}
		if f.j.count("dispose:store:s2") != 0 {
			t.Fatalf("the new instance was cleaned up while the Save is in its code\n%v", f.j.all())
		}

		close(release)
		synctest.Wait()
		if f.j.count("dispose:store:s2") != 1 {
			t.Errorf("after the Save returned: the new store was cleaned up %d times, want 1\n%v", f.j.count("dispose:store:s2"), f.j.all())
		}
		if w.s1.saveCount() != 1 {
			t.Errorf("the write that waited went to the old store %d times, want 1 (it is still the store in force)", w.s1.saveCount())
		}
	})
}

func TestReloadMemoryOnlyToStoreAndBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &fakeStore{}
		f := newFx(t, func(f *fx) { f.stores = map[string]*fakeStore{"s": st} })
		defer f.stop()
		ctx := context.Background()
		if _, err := f.saver.Restore(ctx, true, time.Now()); err != nil {
			t.Fatal(err)
		}
		f.startSaver()
		warnings := func() int {
			n := 0
			for _, m := range f.logged("WARN") {
				if msg, _ := m["msg"].(string); strings.Contains(msg, "kept in memory only") {
					n++
				}
			}
			return n
		}
		atStart := warnings()
		reload := func(c Change) {
			t.Helper()
			if err := f.eng.Reload(ctx, c); err != nil {
				t.Fatalf("Reload %s: %v", c, err)
			}
		}
		a1 := func(models ...string) Change {
			return PutAccount(account.Account{ID: "a1", Adapter: "up", Models: models})
		}

		withStore := f.opts
		withStore.AllowMemoryOnlyState = false
		reload(ReplaceConfig(withConfig(f.entries, "store", "s"), withStore))
		if st.saveCount() != 1 || st.loadCount() != 0 {
			t.Fatalf("the new store was saved into %d times and read %d times, want 1 and 0", st.saveCount(), st.loadCount())
		}
		reload(a1("m", "m2", "m3"))
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if st.saveCount() != 2 {
			t.Errorf("the store was saved into %d times, want 2: a change is saved there once the choice is a store", st.saveCount())
		}

		reload(ReplaceConfig(f.entries, f.opts))
		reload(a1("m", "m2"))
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if st.saveCount() != 2 {
			t.Errorf("the store was saved into %d times, want 2: nothing after the choice is memory only", st.saveCount())
		}
		if n := warnings() - atStart; n != 1 {
			t.Errorf("%d warnings that the state is kept in memory only, want 1", n)
		}
		if f.j.count("dispose:store:s") != 1 {
			t.Errorf("the store was cleaned up %d times, want 1\n%v", f.j.count("dispose:store:s"), f.j.all())
		}
	})
}

func TestReloadZeroAccountsAndStoreSwap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		oldStore, newStore := &fakeStore{}, &fakeStore{}
		f := newFx(t, withStores("old", map[string]*fakeStore{"old": oldStore, "new": newStore}))
		defer f.stop()
		if err := f.eng.Reload(context.Background(), RemoveAccount("a1")); err != nil {
			t.Fatal(err)
		}
		if len(f.acct.Accounts()) != 0 {
			t.Fatal("last account remains")
		}
		entries := withConfig(f.entries, "store", "new")
		if err := f.eng.Reload(context.Background(), ReplaceConfig(entries, f.opts)); err != nil {
			t.Fatal(err)
		}
		if oldStore.saveCount() != 0 || newStore.saveCount() != 0 {
			t.Fatal("store swap saved an empty account table")
		}
		if err := f.saver.Final(); err != nil {
			t.Fatal(err)
		}
		if newStore.saveCount() != 0 {
			t.Fatal("final save wrote an empty account table")
		}
	})
}
