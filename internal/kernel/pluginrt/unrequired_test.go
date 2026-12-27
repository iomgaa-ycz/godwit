package pluginrt

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type recordLog struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *recordLog) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordLog) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recs = append(h.recs, r.Clone())
	return nil
}

func (h *recordLog) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordLog) WithGroup(string) slog.Handler      { return h }

type unrequiredWarning struct {
	plugin, service string
	attrs           map[string]string
}

func (h *recordLog) warnings() []unrequiredWarning {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []unrequiredWarning
	for _, r := range h.recs {
		if r.Level != slog.LevelWarn {
			continue
		}
		w := unrequiredWarning{attrs: map[string]string{}}
		r.Attrs(func(a slog.Attr) bool {
			w.attrs[a.Key] = a.Value.String()
			return true
		})
		if _, ok := w.attrs["service"]; !ok {
			continue
		}
		w.plugin, w.service = w.attrs["plugin"], w.attrs["service"]
		out = append(out, w)
	}
	return out
}

func newRTRecord(t *testing.T, ms ...contract.Manifest) (*Runtime, *recordLog) {
	t.Helper()
	h := &recordLog{}
	log := slog.New(h)
	rt, err := New(ms, hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	return rt, h
}

func providerOf(id string, names ...string) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{}, Provides: names, Apply: func(c contract.Ctx) error {
		for _, n := range names {
			if err := c.Provide(n, "secret-value-of-"+n); err != nil {
				return wrap(err)
			}
		}
		return nil
	}}
}

func requirerOf(id string, names ...string) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{}, Requires: names, Apply: func(c contract.Ctx) error {
		for _, n := range names {
			c.Service(n)
		}
		return nil
	}}
}

func TestSetHasIngress(t *testing.T) {
	route := contract.Route{Method: "POST", Path: "/x"}
	withIngress := contract.Manifest{ID: "in", Slots: []string{"ingress"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().Ingress(route, fakeIngress{})
		return wrap(err)
	}}
	for _, tc := range []struct {
		name    string
		ms      []contract.Manifest
		entries []Entry
		want    bool
	}{
		{"an ingress is registered", []contract.Manifest{withIngress}, []Entry{ent("in", "{}")}, true},
		{"only another slot", []contract.Manifest{stratPlugin("s", "k", nil, nil)}, []Entry{ent("s", "{}")}, false},
		{"the ingress plugin is not configured", []contract.Manifest{withIngress, stratPlugin("s", "k", nil, nil)}, []Entry{ent("s", "{}")}, false},
		{"no plugin at all", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := newRT(t, tc.ms...)
			if len(tc.entries) > 0 {
				reconcile(t, rt, tc.entries...)
			}
			s, release := rt.Acquire()
			defer release()
			if got := s.HasIngress(); got != tc.want {
				t.Errorf("HasIngress() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUnrequiredServiceWarned(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ms      []contract.Manifest
		entries []Entry
		want    []string
	}{
		{
			"nobody requires it",
			[]contract.Manifest{providerOf("p", "svc")},
			[]Entry{ent("p", "{}")},
			[]string{"p/svc"},
		},
		{
			"a requirer is in the set",
			[]contract.Manifest{providerOf("p", "svc"), requirerOf("q", "svc")},
			[]Entry{ent("p", "{}"), ent("q", "{}")},
			nil,
		},
		{
			"the requirer is registered but not configured",
			[]contract.Manifest{providerOf("p", "svc"), requirerOf("q", "svc")},
			[]Entry{ent("p", "{}")},
			[]string{"p/svc"},
		},
		{
			"two services, one required: the other is named, in name order",
			[]contract.Manifest{providerOf("p", "svc.z", "svc.b"), providerOf("o", "svc.a"), requirerOf("q", "svc.a")},
			[]Entry{ent("p", "{}"), ent("o", "{}"), ent("q", "{}")},
			[]string{"p/svc.b", "p/svc.z"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, h := newRTRecord(t, tc.ms...)
			reconcile(t, rt, tc.entries...)
			var got []string
			for _, w := range h.warnings() {
				got = append(got, w.plugin+"/"+w.service)

				if want := []string{"gen", "plugin", "service"}; !slices.Equal(slices.Sorted(maps.Keys(w.attrs)), want) {
					t.Errorf("warning attributes %v, want only %v", slices.Sorted(maps.Keys(w.attrs)), want)
				}
				for k, v := range w.attrs {
					if strings.Contains(v, "secret-value") {
						t.Errorf("warning attribute %s holds a service value: %q", k, v)
					}
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("warnings %v, want %v", got, tc.want)
			}
			for _, m := range tc.ms {
				var want uint64
				for _, g := range tc.want {
					if strings.HasPrefix(g, m.ID+"/") {
						want++
					}
				}
				if n := runtimeCount(rt, m.ID, hook.EventUnrequired); n != want {
					t.Errorf("count of %s under %s = %d, want %d", hook.EventUnrequired, m.ID, n, want)
				}
			}
		})
	}
}

func TestUnrequiredServiceNotCheckedOnRepublish(t *testing.T) {
	var rep contract.Republisher
	p := providerOf("p", "svc")
	p.Slots = []string{"strategy"}
	provide := p.Apply
	p.Apply = func(c contract.Ctx) error {
		if err := provide(c); err != nil {
			return err
		}
		if _, err := c.Registry().Strategy("base", &fakeStrat{tag: "base"}); err != nil {
			return wrap(err)
		}
		r, err := c.Republisher()
		rep = r
		return wrap(err)
	}
	rt, h := newRTRecord(t, p)
	reconcile(t, rt, ent("p", "{}"))
	if n := len(h.warnings()); n != 1 || runtimeCount(rt, "p", hook.EventUnrequired) != 1 {
		t.Fatalf("after Reconcile: %d warnings, count %d; want 1 and 1", n, runtimeCount(rt, "p", hook.EventUnrequired))
	}
	before := gen(rt)
	if err := rep.Republish(only("x")); err != nil {
		t.Fatal(err)
	}
	if gen(rt) != before+1 {
		t.Fatalf("generation %d after Republish, want %d: it did not publish", gen(rt), before+1)
	}
	if n := len(h.warnings()); n != 1 || runtimeCount(rt, "p", hook.EventUnrequired) != 1 {
		t.Errorf("after Republish: %d warnings, count %d; want 1 and 1", n, runtimeCount(rt, "p", hook.EventUnrequired))
	}
}
