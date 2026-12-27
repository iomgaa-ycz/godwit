package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func TestNewRefusesWithoutAuth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()

		accts, err := account.New([]account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}}})
		if err != nil {
			t.Fatal(err)
		}
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)

		noAuth := pluginrt.Entry{ID: "kind", Config: json.RawMessage(`"v1"`)}
		rt, err := pluginrt.New([]contract.Manifest{plugin("kind", func(c contract.Ctx) error {
			_, err := c.Registry().Kind(kindName, f.kind)
			return err //nolint:wrapcheck
		}, "kind")}, g, log)
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.Reconcile([]pluginrt.Entry{noAuth}); err != nil {
			t.Fatal(err)
		}
		if _, err := New(rt, accts, persist.NewSaver(rt, accts, g, log), g, log, Options{}, []pluginrt.Entry{noAuth}); err == nil || !strings.Contains(err.Error(), "no auth plugin") {
			t.Fatalf("New without auth: %v, want the no-auth error", err)
		}
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}

		bare, err := pluginrt.New(nil, g, log)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := New(bare, accts, persist.NewSaver(bare, accts, g, log), g, log, Options{}, nil); err == nil {
			t.Fatal("New on a runtime never reconciled succeeded")
		}

		memOnly := Options{AllowMemoryOnlyState: true}
		saver := persist.NewSaver(f.rt, accts, g, log)
		for name, call := range map[string]func() error{
			"runtime":  func() error { _, err := New(nil, accts, saver, g, log, memOnly, nil); return err },
			"accounts": func() error { _, err := New(f.rt, nil, saver, g, log, memOnly, nil); return err },
			"saver":    func() error { _, err := New(f.rt, accts, nil, g, log, memOnly, nil); return err },
			"guard":    func() error { _, err := New(f.rt, accts, saver, nil, log, memOnly, nil); return err },
			"logger":   func() error { _, err := New(f.rt, accts, saver, g, nil, memOnly, nil); return err },
		} {
			if call() == nil {
				t.Errorf("New with a nil %s succeeded", name)
			}
		}
	})
}

type emptyStore struct{}

func (emptyStore) Load(context.Context) (contract.State, error) { return contract.State{}, nil }
func (emptyStore) Save(context.Context, contract.State) error   { return nil }

func TestCheckSet(t *testing.T) {
	cases := []struct {
		name                 string
		auth, ingress, store bool
		allowMemoryOnly      bool
		wantIs               error
		wantSelectErr        bool
	}{
		{name: "no auth", ingress: true, store: true, wantIs: errNoAuth},
		{name: "no auth and no ingress, auth is asked first", store: true, wantIs: errNoAuth},
		{name: "nothing at all", wantIs: errNoAuth},
		{name: "no ingress", auth: true, store: true, wantIs: errNoIngress},
		{name: "no ingress and a wrong store choice, ingress is asked first", auth: true, wantIs: errNoIngress},
		{name: "no store and no switch", auth: true, ingress: true, wantSelectErr: true},
		{name: "a store and the switch", auth: true, ingress: true, store: true, allowMemoryOnly: true, wantSelectErr: true},
		{name: "a store and no switch", auth: true, ingress: true, store: true},
		{name: "no store and the switch", auth: true, ingress: true, allowMemoryOnly: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ms []contract.Manifest
			var entries []pluginrt.Entry
			add := func(id string, apply func(contract.Registry) error) {
				ms = append(ms, plugin(id, func(ctx contract.Ctx) error { return apply(ctx.Registry()) }, id))
				entries = append(entries, pluginrt.Entry{ID: id, Config: json.RawMessage(`{}`)})
			}
			if c.auth {
				add("auth", func(r contract.Registry) error {
					_, err := r.Auth("auth", &fakeAuth{})
					return err //nolint:wrapcheck
				})
			}
			if c.ingress {
				add("ingress", func(r contract.Registry) error {
					_, err := r.Ingress(contract.Route{Method: http.MethodPost, Path: callPath}, &fakeIngress{})
					return err //nolint:wrapcheck
				})
			}
			if c.store {
				add("store", func(r contract.Registry) error {
					_, err := r.Store(emptyStore{})
					return err //nolint:wrapcheck
				})
			}
			log := slog.New(slog.DiscardHandler)
			rt, err := pluginrt.New(ms, hook.NewGuard(log), log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			if err := rt.Reconcile(entries); err != nil {
				t.Fatal(err)
			}
			set, release := rt.Acquire()
			defer release()

			choice, got := checkSet(set, Options{AllowMemoryOnlyState: c.allowMemoryOnly})
			switch {
			case c.wantIs != nil:
				if !errors.Is(got, c.wantIs) {
					t.Errorf("checkSet = %v, want %v", got, c.wantIs)
				}
			case c.wantSelectErr:
				_, want := persist.Select(set, c.allowMemoryOnly)
				if want == nil {
					t.Fatal("the case is wrong: persist.Select accepts this set")
				}
				if got == nil || errors.Is(got, errNoAuth) || errors.Is(got, errNoIngress) || !strings.Contains(got.Error(), want.Error()) {
					t.Errorf("checkSet = %v, want an error that carries Select's: %v", got, want)
				}
			case got != nil:
				t.Errorf("checkSet = %v, want nil", got)
			default:

				want, err := persist.Select(set, c.allowMemoryOnly)
				if err != nil {
					t.Fatalf("the case is wrong: persist.Select refuses this set: %v", err)
				}
				if choice.MemoryOnly != want.MemoryOnly || choice.Store.PluginID != want.Store.PluginID {
					t.Errorf("checkSet gave the choice %+v, want Select's %+v", choice, want)
				}
			}
		})
	}
}

func TestNewRefusesWithoutAStoreChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.expectNewErr = true
			f.opts.AllowMemoryOnlyState = false
		})
		defer f.stop()
		if f.eng != nil || f.newErr == nil || !strings.Contains(f.newErr.Error(), "allow_memory_only_state") {
			t.Fatalf("New gave engine %v and error %v, want no engine and the store rule's error", f.eng, f.newErr)
		}
	})
}

func TestRoutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		panics := false
		f := newFx(t, func(f *fx) {
			f.api = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if panics {
					panic("admin route")
				}
				w.WriteHeader(http.StatusTeapot)
			})
		})
		defer f.stop()

		if rec := f.serve(false); rec.Code != http.StatusOK || rec.Body.String() != "hello" {
			t.Fatalf("call route: %d %q", rec.Code, rec.Body.String())
		}
		if f.j.count("ingress.Receive") != 1 {
			t.Fatalf("the ingress was not asked: %v", f.j.all())
		}

		admin := httptest.NewRequestWithContext(context.Background(), http.MethodGet, adminPath, nil)
		if rec := f.serveReq(admin); rec.Code != http.StatusTeapot {
			t.Fatalf("admin route: %d", rec.Code)
		}
		panics = true
		if rec := f.serveReq(httptest.NewRequestWithContext(context.Background(), http.MethodGet, adminPath, nil)); rec.Code != http.StatusInternalServerError {
			t.Fatalf("panicking admin route: %d, want 500", rec.Code)
		}
		if n := f.count(hook.SlotAPI, "api", hook.EventPanic); n != 1 {
			t.Fatalf("admin panic counted %d times", n)
		}

		for _, r := range []*http.Request{
			httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/nowhere", nil),
			httptest.NewRequestWithContext(context.Background(), http.MethodGet, callPath, nil),
			httptest.NewRequestWithContext(context.Background(), http.MethodPost, callPath+"/x", nil),
			httptest.NewRequestWithContext(context.Background(), http.MethodPost, adminPath, nil),
		} {
			if rec := f.serveReq(r); rec.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d, want 404", r.Method, r.URL.Path, rec.Code)
			}
		}
	})
}

func TestSwapMidCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var kind2 *fakeKind
		f := newFx(t, func(f *fx) {
			kind2 = newFakeKind(f, "kind2")
			kind2.caps = f.kind.caps
			f.kinds["v2"] = kind2
			first := true
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				if first {
					first = false
					<-release
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		defer f.stop()

		done := make(chan *httptest.ResponseRecorder)
		go func() { done <- f.serve(false) }()
		synctest.Wait()

		entries := make([]pluginrt.Entry, len(f.entries))
		copy(entries, f.entries)
		for i := range entries {
			if entries[i].ID == "kind" {
				entries[i].Config = json.RawMessage(`"v2"`)
			}
		}
		if err := f.rt.Reconcile(entries); err != nil {
			t.Fatal(err)
		}
		inflight := func() int64 {
			for _, s := range f.rt.Statuses() {
				if s.ID != "kind" {
					continue
				}
				var n int64
				for _, r := range s.Retiring {
					for _, set := range r.Sets {
						n += set.InFlight
					}
				}
				return n
			}
			return -1
		}
		if n := inflight(); n != 1 {
			t.Fatalf("old set's calls in flight during the call: %d, want 1", n)
		}

		close(release)
		if rec := <-done; rec.Code != http.StatusOK {
			t.Fatalf("call across the swap: %d", rec.Code)
		}
		synctest.Wait()
		if f.j.count("kind.Complete") != 1 || f.j.count("kind2.Complete") != 0 {
			t.Fatalf("the call did not keep its own set: %v", f.j.all())
		}
		if n := inflight(); n != 0 {
			t.Fatalf("old set's calls in flight after the call: %d, want 0", n)
		}
		if f.j.count("dispose:kind:v1") != 1 {
			t.Fatalf("old kind instance not cleaned up: %v", f.j.all())
		}

		if rec := f.serve(false); rec.Code != http.StatusOK || f.j.count("kind2.Complete") != 1 {
			t.Fatalf("next call: %d, journal %v", rec.Code, f.j.all())
		}
	})
}

func TestNewRefusesAccountsThatDoNotParse(t *testing.T) {
	const credText = "tok-pool-1"
	accounts := func() []account.Account {
		return []account.Account{
			{
				ID: "a1", Adapter: "up", Models: []string{"m"},
				Credential: contract.NewCredential([]byte(credText)), Settings: json.RawMessage(`{"n":1}`),
			},
			{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true, Settings: json.RawMessage(`{"n":2}`)},
		}
	}
	refused := func(t *testing.T, f *fx) string {
		t.Helper()
		if f.newErr == nil || f.eng != nil {
			t.Fatalf("New gave engine %v and error %v, want no engine and an error", f.eng, f.newErr)
		}
		msg := f.newErr.Error()
		if strings.Contains(msg, credText) || strings.Contains(f.logs.String(), credText) {
			t.Fatalf("the credential is in the error or the log: %q", msg)
		}
		return msg
	}

	t.Run("ParseAccount returns an error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.expectNewErr = true
				f.accounts = accounts()
				f.ups[0].parse = func(raw json.RawMessage) (any, error) {
					return nil, fmt.Errorf("endpoint missing in %s", raw)
				}
			})
			defer f.stop()
			msg := refused(t, f)

			for _, want := range []string{`account "a1"`, `account "t1"`, "endpoint missing in", `adapter "up"`} {
				if !strings.Contains(msg, want) {
					t.Errorf("the error lacks %q: %s", want, msg)
				}
			}
		})
	})

	t.Run("ParseAccount panics", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.expectNewErr = true
				f.accounts = accounts()
				f.ups[0].parsePanic = true
			})
			defer f.stop()
			msg := refused(t, f)
			if !strings.Contains(msg, `account "a1"`) || !strings.Contains(msg, "panic") {
				t.Errorf("the error does not say which account and that it panicked: %s", msg)
			}

			if n := f.count(hook.SlotUpstream, "up-up", hook.EventPanic); n != 2 {
				t.Errorf("panics counted %d times, want 2 (one per account)", n)
			}
		})
	})

	t.Run("the adapter is not in the plugin set", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.expectNewErr = true
				f.accounts = append(accounts(), account.Account{ID: "g1", Adapter: "ghost", Models: []string{"m"}})
			})
			defer f.stop()
			msg := refused(t, f)
			if !strings.Contains(msg, `account "g1"`) || !strings.Contains(msg, `"ghost"`) {
				t.Errorf("the error does not name the account and its adapter: %s", msg)
			}
			if strings.Contains(msg, `account "a1"`) {
				t.Errorf("an account that parses is named as a failure: %s", msg)
			}
		})
	})

	t.Run("Send gets the parsed settings", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) { f.accounts = accounts()[:1] })
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if len(f.ups[0].parsed) != 1 || string(f.ups[0].parsed[0]) != `{"n":1}` {
				t.Fatalf("ParseAccount was given %q", f.ups[0].parsed)
			}
			f.ups[0].mu.Lock()
			defer f.ups[0].mu.Unlock()
			if got := f.ups[0].accts[0].Settings; got != (parsedSettings{raw: `{"n":1}`}) {
				t.Fatalf("Send got settings %#v, want ParseAccount's result", got)
			}
		})
	})
}
