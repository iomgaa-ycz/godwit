package chat_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func callInto(ctx context.Context, w *world, headers map[string]string, done chan<- reply) {
	res, err := w.doHeaders(ctx, request(false, ""), headers)
	if err != nil {
		done <- reply{body: []byte(err.Error())}
		return
	}
	b, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		b = append(b, err.Error()...)
	}
	done <- reply{status: res.StatusCode, header: res.Header, body: b}
}

func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not happen within 30 seconds", what)
		return *new(T)
	}
}

func TestProjectFullEndToEnd(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	entered, release := make(chan struct{}, 3), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ []byte) {
		entered <- struct{}{}
		<-release
		jsonReply(rw, http.StatusOK, string(sample))
	})
	projects := map[string]engine.Project{"eval": {Limits: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true}}}
	w := worldOn(t, u, options{authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`, eng: engine.Options{Projects: projects}})
	headers := map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "eval"}
	done := make(chan reply, 3)
	go callInto(t.Context(), w, headers, done)
	within(t, entered, "the first call reaching the upstream")
	for range 2 {
		go callInto(t.Context(), w, headers, done)
	}
	refused := within(t, done, "the refusal")
	let()
	for range 2 {
		if r := within(t, done, "a held or queued call"); r.status != http.StatusOK {
			t.Fatalf("a held or queued call got %d %s", r.status, r.body)
		}
	}
	const body = `{"error":{"code":"project_full","message":"project \"eval\" is at its concurrency limit and its queue is full","type":"rate_limit_error"}}`
	if strings.TrimSpace(string(refused.body)) != body || refused.header.Get("Retry-After") != "1" || refused.header.Get("X-Godwit-Outcome") != "refused" || refused.header.Get("X-Godwit-Project") != "eval" || refused.header.Get("X-Godwit-Account") != "" {
		t.Fatalf("status %d body %s headers %v", refused.status, refused.body, refused.header)
	}
}

func TestProjectQueueDrainsOnShutdown(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	entered, release := make(chan struct{}, 3), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ []byte) {
		entered <- struct{}{}
		<-release
		jsonReply(rw, http.StatusOK, string(sample))
	})
	projects := map[string]engine.Project{"eval": {Limits: admission.Limits{MaxConcurrency: 1}, Written: engine.LimitFields{MaxConcurrency: true}}}
	w := worldOn(t, u, options{authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`, eng: engine.Options{Projects: projects}})
	headers := map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "eval"}
	done := make(chan reply, 2)
	go callInto(t.Context(), w, headers, done)
	within(t, entered, "the first call reaching the upstream")
	go callInto(t.Context(), w, headers, done)
	deadline := time.Now().Add(30 * time.Second)
	for queued := false; !queued; {
		if time.Now().After(deadline) {
			t.Fatal("the second call never queued for the project")
		}
		calls, err := w.eng.AdminCalls(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		queued = slices.ContainsFunc(calls, func(c ledgerapi.AdminCall) bool { return c.Stage == contract.WaitProject })
		time.Sleep(10 * time.Millisecond)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- w.srv.Config.Shutdown(t.Context()) }()
	let()
	for range 2 {
		if r := within(t, done, "a call in flight at shutdown"); r.status != http.StatusOK {
			t.Fatalf("a call in flight at shutdown got %d %s", r.status, r.body)
		}
	}
	if err := within(t, stopped, "the shutdown"); err != nil {
		t.Fatal(err)
	}
	if calls, err := w.eng.AdminCalls(t.Context(), time.Now()); err != nil || len(calls) != 0 {
		t.Fatalf("calls left in flight %v %v", calls, err)
	}
	var waits []int
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordCallEnd {
			waits = append(waits, len(projectWaitsOf(rec)))
		}
	}
	if slices.Sort(waits); !slices.Equal(waits, []int{0, 1}) {
		t.Fatalf("project waits per call %v", waits)
	}
}

func projectWaitsOf(rec contract.Record) []contract.WaitRecord {
	var out []contract.WaitRecord
	for _, w := range rec.Call.Waits {
		if w.Stage == contract.WaitProject {
			out = append(out, w)
		}
	}
	return out
}
