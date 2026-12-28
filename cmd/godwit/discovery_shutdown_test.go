package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

type gateHandler struct {
	inner            slog.Handler
	msg              string
	entered, release chan struct{}
	once             *sync.Once
}

func (h *gateHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *gateHandler) Handle(ctx context.Context, r slog.Record) error {
	if strings.HasPrefix(r.Message, h.msg) {
		h.once.Do(func() { close(h.entered) })
		<-h.release
	}
	return h.inner.Handle(ctx, r) //nolint:wrapcheck
}

func (h *gateHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return &gateHandler{inner: h.inner.WithAttrs(a), msg: h.msg, entered: h.entered, release: h.release, once: h.once}
}

func (h *gateHandler) WithGroup(name string) slog.Handler {
	return &gateHandler{inner: h.inner.WithGroup(name), msg: h.msg, entered: h.entered, release: h.release, once: h.once}
}

func TestRunWaitsForALateListWriteThatLandsBeforeTheFinalDrain(t *testing.T) {
	hold := make(chan struct{})
	releaseHold := sync.OnceFunc(func() { close(hold) })
	defer releaseHold()
	u, auths := upstream(t, hold)
	p := &discoveryLifecycle{
		started: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{}),
		parseEntered: make(chan struct{}), parseRelease: make(chan struct{}),
	}
	lifecycle = p
	releasePull := sync.OnceFunc(func() { close(p.release) })
	releaseParse := sync.OnceFunc(func() { close(p.parseRelease) })
	t.Cleanup(releasePull)
	t.Cleanup(releaseParse)
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: discovery-lifecycle\n", map[string]string{
		"a1": `{"adapter":"discovery-probe","auto_models":true,"credential":"not-real"}`,
		"s1": accountFile(u.URL),
	}, stateNone)
	write(t, d.config, readFile(t, d.config)+"shutdown_wait: 30s\n")
	path := filepath.Join(d.dir, "discovery", "a1.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "occupied"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := &logBuf{}
	gate := &gateHandler{
		inner: slog.NewJSONHandler(logs, nil), msg: "a model list file cannot be deleted",
		entered: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{},
	}
	releaseGate := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(releaseGate)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{logs: logs, done: make(chan error, 1), cancel: cancel}
	go func() { r.done <- run(ctx, d.config, slog.New(gate), io.Discard) }()
	t.Cleanup(cancel)
	addr := r.started(t)
	await(t, p.started, "the discovery pull to start")
	write(t, filepath.Join(d.accounts, "a1.json"), `{"adapter":"discovery-probe","auto_models":true,"credential":"another","settings":{"block":true}}`)
	await(t, p.parseEntered, "the hot reload to block in the adapter")
	answered := make(chan struct{}, 1)
	go func() {
		_, _, _ = postChatAs(addr, callerKey)
		answered <- struct{}{}
	}()
	select {
	case <-auths:
	case <-time.After(10 * time.Second):
		t.Fatal("the chat request did not reach the upstream")
	}
	cancel()
	await(t, p.canceled, "the pull to be canceled")
	releasePull()
	time.Sleep(500 * time.Millisecond)
	releaseParse()
	await(t, gate.entered, "the late list write of the reload to block")
	releaseHold()
	select {
	case <-answered:
	case <-time.After(10 * time.Second):
		t.Fatal("the chat request never ended")
	}
	select {
	case err := <-r.done:
		t.Fatalf("run returned while the late list write was still pending: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}
	releaseGate()
	if err := r.wait(t, 10*time.Second); err != nil {
		t.Fatal(err)
	}
}
