package hook_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type panicky struct{}

func (panicky) ObserveRecord(context.Context, contract.Record) { panic("record") }

func (panicky) ObserveEvent(context.Context, *contract.Call, *contract.Attempt, contract.Event) {
	panic("event")
}

func TestGuardRecoversPluginPanics(t *testing.T) {
	var obs contract.Observer = panicky{}
	apply := func(contract.Ctx) error { panic("apply") }
	cleanup := func() { panic("cleanup") }
	task := func(context.Context) error { panic("task") }
	republish := func(contract.Registry) error { panic("republish") }

	cases := []struct {
		name string
		key  hook.Key
		call func() error
	}{
		{
			"Apply",
			hook.Key{Slot: hook.SlotRuntime, PluginID: "p-apply", Event: hook.EventApplyPanic},
			func() error { return apply(nil) },
		},
		{
			"cleanup",
			hook.Key{Slot: hook.SlotRuntime, PluginID: "p-cleanup", Event: hook.EventDisposePanic},
			func() error { cleanup(); return nil },
		},
		{
			"task",
			hook.Key{Slot: hook.SlotRuntime, PluginID: "p-task", Event: hook.EventTaskPanic},
			func() error { return task(t.Context()) },
		},
		{
			"Republish fn",
			hook.Key{Slot: hook.SlotRuntime, PluginID: "p-repub", Event: hook.EventRepublishPanic},
			func() error { return republish(nil) },
		},
		{
			"ObserveRecord",
			hook.Key{Slot: hook.SlotObserver, PluginID: "p-rec", Event: hook.EventPanic},
			func() error { obs.ObserveRecord(t.Context(), contract.Record{}); return nil },
		},
		{
			"ObserveEvent",
			hook.Key{Slot: hook.SlotObserver, PluginID: "p-ev", Event: hook.EventPanic},
			func() error { obs.ObserveEvent(t.Context(), nil, nil, contract.Event{}); return nil },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			g := hook.NewGuard(slog.New(slog.NewJSONHandler(&buf, nil)))
			err := g.Call(c.key, c.call)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("err = %v, want an *InternalError", err)
			}
			if !strings.Contains(ie.Message, c.key.Slot) || !strings.Contains(ie.Message, c.key.PluginID) {
				t.Errorf("Message %q does not name slot %q and plugin %q", ie.Message, c.key.Slot, c.key.PluginID)
			}
			if ie.Err == nil {
				t.Error("Err does not carry the panic")
			}
			if got := g.Counts(); len(got) != 1 || got[c.key] != 1 {
				t.Errorf("counts = %v, want {%v: 1}", got, c.key)
			}
			log := buf.String()
			for _, want := range []string{"runtime/debug.Stack", "guard_test.go", c.key.PluginID, c.key.Slot} {
				if !strings.Contains(log, want) {
					t.Errorf("log lacks %q: %s", want, log)
				}
			}
		})
	}
}

func TestGuardPassesErrorsThrough(t *testing.T) {
	var buf bytes.Buffer
	g := hook.NewGuard(slog.New(slog.NewJSONHandler(&buf, nil)))
	want := errors.New("plain")
	key := hook.Key{Slot: hook.SlotRuntime, PluginID: "p", Event: hook.EventApplyPanic}
	if err := g.Call(key, func() error { return want }); !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if err := g.Call(key, func() error { return nil }); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
	if got := g.Counts(); len(got) != 0 {
		t.Errorf("counts = %v, want none", got)
	}
	if buf.Len() != 0 {
		t.Errorf("logged %s, want nothing", buf.String())
	}
}

func TestGuardWrapsPanicError(t *testing.T) {
	g := hook.NewGuard(slog.New(slog.DiscardHandler))
	cause := errors.New("cause")
	err := g.Call(hook.Key{Slot: "auth", PluginID: "p", Event: hook.EventPanic}, func() error { panic(cause) })
	if !errors.Is(err, cause) {
		t.Errorf("err = %v, want it to wrap %v", err, cause)
	}
}

func TestGuardCountsConcurrently(t *testing.T) {
	g := hook.NewGuard(slog.New(slog.DiscardHandler))
	a := hook.Key{Slot: hook.SlotObserver, PluginID: "a", Event: hook.EventDropped}
	b := hook.Key{Slot: hook.SlotObserver, PluginID: "b", Event: hook.EventDropped}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				g.Count(a)
				g.Count(b)
				if len(g.Counts()) > 2 {
					t.Error("more than two counters")
				}
			}
		})
	}
	wg.Wait()
	if got := g.Counts(); got[a] != 8000 || got[b] != 8000 || len(got) != 2 {
		t.Errorf("counts = %v, want a and b at 8000", got)
	}
}
