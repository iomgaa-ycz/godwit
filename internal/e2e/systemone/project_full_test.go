package systemone_test

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func sendInto(ctx context.Context, w *world, q req, done chan<- reply) {
	res, err := w.do(ctx, q)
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

func TestProjectFullHTTP(t *testing.T) {
	answer := okReply(t)
	entered, release := make(chan struct{}, 2), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ string) {
		entered <- struct{}{}
		<-release
		jsonReply(rw, http.StatusOK, answer)
	})
	projects := map[string]engine.Project{"eval": {Limits: admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}, Written: engine.LimitFields{MaxConcurrency: true, QueueWait: true}}}
	cfg := `{"keys":[{"id":"lab-a","key":"` + callerKey + `","projects":["eval"]}]}`
	w := worldOnWith(t, u, options{authCfg: cfg, eng: engine.Options{Projects: projects}})
	q := req{body: okRequest(t), key: callerKey, header: map[string]string{"X-Godwit-Project": "eval"}}
	held, refused := make(chan reply, 1), make(chan reply, 1)
	go sendInto(t.Context(), w, q, held)
	within(t, entered, "the held call reaching the upstream")
	go sendInto(t.Context(), w, q, refused)
	r := within(t, refused, "the refusal")
	let()
	const want = `{"detail":{"error_type":"api_error","code":"project_full","message":"project \"eval\" is at its concurrency limit and the call waited past queue_wait"}}`
	if r.status != http.StatusTooManyRequests || string(r.body) != want || r.header.Get("Retry-After") != "1" || r.header.Values("X-Should-Retry") != nil {
		t.Fatalf("status %d, body %s, headers %v", r.status, r.body, r.header)
	}
	if h := within(t, held, "the held call"); h.status != http.StatusOK {
		t.Fatalf("the held call got %d %s", h.status, h.body)
	}
}
