package hook_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type concurrentIngress struct {
	*fakeIngress
	w                http.ResponseWriter
	calls            []string
	entered, release chan struct{}
}

func (in *concurrentIngress) OpenStream(_ context.Context, w http.ResponseWriter, _ *contract.Call) (contract.StreamWriter, error) {
	in.calls = append(in.calls, "open")
	in.w = w
	w.Header().Set("Content-Type", "stream")
	w.WriteHeader(http.StatusOK)
	return concurrentStream{in}, nil
}

func (in *concurrentIngress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	in.calls = append(in.calls, "whole")
	w.Header().Set("Content-Type", "whole")
	w.WriteHeader(o.StatusCode())
	_, err := w.Write([]byte("whole\n"))
	return err //nolint:wrapcheck
}

type concurrentStream struct{ in *concurrentIngress }

func (s concurrentStream) Event(context.Context, contract.Event) error {
	s.in.calls = append(s.in.calls, "event")
	if s.in.entered != nil {
		close(s.in.entered)
		<-s.in.release
	}
	_, err := s.in.w.Write([]byte("event\n"))
	return err //nolint:wrapcheck
}

func (s concurrentStream) KeepAlive(context.Context) error {
	s.in.calls = append(s.in.calls, "alive")
	_, err := s.in.w.Write([]byte("alive\n"))
	return err //nolint:wrapcheck
}

func (s concurrentStream) Fail(context.Context, contract.Outcome) error {
	s.in.calls = append(s.in.calls, "fail")
	_, err := s.in.w.Write([]byte("fail\n"))
	return err //nolint:wrapcheck
}
func (s concurrentStream) Close() { s.in.calls = append(s.in.calls, "close") }

func concurrentWriter(t *testing.T, in *concurrentIngress) (*hook.Writer, *httptest.ResponseRecorder) {
	t.Helper()
	g, _ := newGuard()
	rec := httptest.NewRecorder()
	return g.NewWriter(newScope(t), hook.Part[contract.Ingress]{PluginID: "in", Impl: in}, rec, &contract.Call{}, nil, nil), rec
}

func TestWriterConcurrentHeadKeepAliveAndEvents(t *testing.T) {
	in := &concurrentIngress{fakeIngress: &fakeIngress{}}
	w, rec := concurrentWriter(t, in)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 20 {
				if _, v := w.EnsureStream(http.Header{"Request-Id": {"request"}}); v.Kind != hook.VerdictOK {
					t.Errorf("open = %v", v)
				}
				if v := w.WriteKeepAlive(); v.Kind != hook.VerdictOK {
					t.Errorf("alive = %v", v)
				}
				if v := w.WriteEvent(content); v.Kind != hook.VerdictOK {
					t.Errorf("event = %v", v)
				}
				w.Begun()
				w.Broken()
			}
		})
	}
	wg.Wait()
	w.Close()
	if len(in.calls) != 82 || in.calls[0] != "open" || in.calls[len(in.calls)-1] != "close" {
		t.Fatalf("calls = %v", in.calls)
	}
	if rec.Header().Get("Request-Id") != "request" {
		t.Fatalf("headers = %v", rec.Header())
	}
}

func TestWriterOpeningAndFailureAreAtomic(t *testing.T) {
	for range 30 {
		in := &concurrentIngress{fakeIngress: &fakeIngress{}}
		w, rec := concurrentWriter(t, in)
		var wg sync.WaitGroup
		wg.Go(func() { w.EnsureStream(http.Header{"Request-Id": {"request"}}) })
		wg.Go(func() { w.Fail(contract.Outcome{Kind: contract.OutcomeInternal}, nil) })
		wg.Wait()
		w.Close()
		switch {
		case slices.Equal(in.calls, []string{"whole"}):
			if rec.Code != http.StatusInternalServerError || rec.Body.String() != "whole\n" {
				t.Fatalf("whole response = %d %q", rec.Code, rec.Body.String())
			}
		case slices.Equal(in.calls, []string{"open", "fail", "close"}):
			if rec.Code != http.StatusOK || rec.Body.String() != "fail\n" {
				t.Fatalf("stream response = %d %q", rec.Code, rec.Body.String())
			}
		default:
			t.Fatalf("interleaved outcome = %v", in.calls)
		}
	}
}

func TestWriterConcurrentCloseIsOnceAndLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := &concurrentIngress{fakeIngress: &fakeIngress{}, entered: make(chan struct{}), release: make(chan struct{})}
		w, _ := concurrentWriter(t, in)
		if _, v := w.EnsureStream(nil); v.Kind != hook.VerdictOK {
			t.Fatal(v)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if v := w.WriteEvent(content); v.Kind != hook.VerdictOK {
				t.Error(v)
			}
		})
		<-in.entered
		wg.Go(w.Close)
		wg.Go(w.Close)
		close(in.release)
		wg.Wait()
		w.WriteKeepAlive()
		w.WriteOutcome(contract.Outcome{Kind: contract.OutcomeInternal})
		if !slices.Equal(in.calls, []string{"open", "event", "close"}) {
			t.Fatalf("calls = %v", in.calls)
		}
	})
}

type openingIngress struct {
	*fakeIngress
	mode string
}

func (in openingIngress) OpenStream(_ context.Context, w http.ResponseWriter, _ *contract.Call) (contract.StreamWriter, error) {
	w.Header().Set("Content-Type", "stream")
	switch in.mode {
	case "header":
		w.WriteHeader(http.StatusOK)
	case "write":
		if _, err := w.Write([]byte("partial")); err != nil {
			return nil, fmt.Errorf("write opening: %w", err)
		}
	case "flush":
		if err := http.NewResponseController(w).Flush(); err != nil {
			return nil, fmt.Errorf("flush opening: %w", err)
		}
	}
	return nil, errors.New("opening failed")
}

func (in openingIngress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	w.Header().Set("Content-Type", "whole")
	w.WriteHeader(o.StatusCode())
	_, err := w.Write([]byte("whole"))
	return err //nolint:wrapcheck
}

func TestWriterOpeningFailureTracksRealHeaders(t *testing.T) {
	for _, mode := range []string{"before", "header", "write", "flush"} {
		t.Run(mode, func(t *testing.T) {
			g, _ := newGuard()
			rec := httptest.NewRecorder()
			w := g.NewWriter(newScope(t), hook.Part[contract.Ingress]{PluginID: "in", Impl: openingIngress{&fakeIngress{}, mode}}, rec, &contract.Call{}, nil, nil)
			if _, v := w.EnsureStream(nil); v.Kind != hook.VerdictInternal {
				t.Fatalf("open = %v", v)
			}
			if w.Broken() != (mode != "before") {
				t.Fatalf("broken = %v", w.Broken())
			}
			w.Fail(contract.Outcome{Kind: contract.OutcomeInternal}, nil)
			w.Close()
			if mode == "before" {
				if rec.Code != http.StatusInternalServerError || rec.Header().Get("Content-Type") != "whole" || rec.Body.String() != "whole" {
					t.Fatalf("whole = %d %v %q", rec.Code, rec.Header(), rec.Body.String())
				}
			} else if rec.Code != http.StatusOK || rec.Body.String() == "whole" {
				t.Fatalf("wrote after commit: %d %q", rec.Code, rec.Body.String())
			}
		})
	}
}

type bufferedHead struct{ http.ResponseWriter }

func (bufferedHead) WriteHeader(int)             {}
func (bufferedHead) Write(b []byte) (int, error) { return len(b), nil }
func (bufferedHead) Flush()                      {}

func TestResponseProgressOutsideRewrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		outer, progress := hook.TrackResponse(rec)
		buffered := bufferedHead{outer}
		buffered.WriteHeader(http.StatusOK)
		if _, err := buffered.Write([]byte("buffered")); err != nil {
			t.Fatal(err)
		}
		buffered.Flush()
		if progress.Committed() || !progress.LastWrite().IsZero() {
			t.Fatal("buffered data counted as delivered")
		}
		if _, ok := outer.(http.Flusher); !ok {
			t.Fatal("lost Flusher")
		}
		if outer.(interface{ Unwrap() http.ResponseWriter }).Unwrap() != rec {
			t.Fatal("lost Unwrap")
		}
		if err := http.NewResponseController(outer).Flush(); err != nil {
			t.Fatal(err)
		}
		first := progress.LastWrite()
		if !progress.Committed() || first.IsZero() {
			t.Fatal("flush did not commit head")
		}
		time.Sleep(time.Second)
		if err := http.NewResponseController(outer).Flush(); err != nil {
			t.Fatal(err)
		}
		if !progress.LastWrite().Equal(first) {
			t.Fatal("empty flush refreshed byte progress")
		}
		if _, err := outer.Write([]byte("event")); err != nil {
			t.Fatal(err)
		}
		if !progress.LastWrite().After(first) {
			t.Fatal("body write did not refresh progress")
		}
	})
}

type plainResponse struct{ header http.Header }

func (p plainResponse) Header() http.Header       { return p.header }
func (plainResponse) WriteHeader(int)             {}
func (plainResponse) Write(b []byte) (int, error) { return len(b), nil }

func TestResponseProgressPreservesUnsupportedFlush(t *testing.T) {
	w, p := hook.TrackResponse(plainResponse{make(http.Header)})
	if _, ok := w.(http.Flusher); ok {
		t.Fatal("invented Flusher")
	}
	if err := http.NewResponseController(w).Flush(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("flush = %v", err)
	}
	if p.Committed() {
		t.Fatal("unsupported flush committed headers")
	}
}

func TestTryKeepAliveSkipsBusyWriterAndRechecksOutput(t *testing.T) {
	in := &concurrentIngress{fakeIngress: &fakeIngress{}, entered: make(chan struct{}), release: make(chan struct{})}
	w, _ := concurrentWriter(t, in)
	if _, v := w.EnsureStream(nil); v.Kind != hook.VerdictOK {
		t.Fatal(v)
	}
	start := time.Now().Add(-time.Minute)
	done := make(chan struct{})
	go func() { defer close(done); w.WriteEvent(content) }()
	<-in.entered
	opened, sent, next, v := w.TryKeepAlive(nil, start, time.Second)
	if opened || sent || next != 0 || v.Kind != hook.VerdictOK {
		t.Fatalf("busy keepalive=%v %v %v %+v", opened, sent, next, v)
	}
	close(in.release)
	<-done
	opened, sent, next, v = w.TryKeepAlive(nil, start, time.Second)
	if opened || sent || next <= 0 || v.Kind != hook.VerdictOK {
		t.Fatalf("fresh output keepalive=%v %v %v %+v", opened, sent, next, v)
	}
	w.Close()
	if !slices.Equal(in.calls, []string{"open", "event", "close"}) {
		t.Fatalf("calls=%v", in.calls)
	}
}

func TestTryKeepAliveWritesAtomicallyOnceQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := &concurrentIngress{fakeIngress: &fakeIngress{}}
		w, rec := concurrentWriter(t, in)
		start := time.Now()
		time.Sleep(15 * time.Second)
		opened, sent, next, v := w.TryKeepAlive(http.Header{"Request-Id": {"held"}}, start, 15*time.Second)
		if !opened || !sent || next != 15*time.Second || v.Kind != hook.VerdictOK {
			t.Fatalf("quiet keepalive=%v %v %v %+v", opened, sent, next, v)
		}
		if rec.Body.String() != "alive\n" || rec.Header().Get("Request-Id") != "held" {
			t.Fatalf("response=%v %q", rec.Header(), rec.Body.String())
		}
		_, sent, next, v = w.TryKeepAlive(nil, start, 15*time.Second)
		if sent || next != 15*time.Second || v.Kind != hook.VerdictOK {
			t.Fatalf("duplicate keepalive=%v %v %+v", sent, next, v)
		}
		w.Close()
	})
}

func TestIdentitySnapshotKeepaliveAndReleaseShareOpeningLock(t *testing.T) {
	for range 30 {
		in := &concurrentIngress{fakeIngress: &fakeIngress{}}
		w, rec := concurrentWriter(t, in)
		start := time.Now().Add(-time.Minute)
		snapshot := func(id string) http.Header {
			return http.Header{"Request-Id": {id}, "X-Godwit-Call-Id": {"call"}, "X-Godwit-Policy": {"standard"}, "X-Godwit-Model": {id + "-model"}, "X-Godwit-Upstream-Model": {id + "-upstream"}, "X-Godwit-Account": {id + "-account"}}
		}
		var wg sync.WaitGroup
		wg.Go(func() { w.TryKeepAlive(snapshot("held"), start, 15*time.Second) })
		wg.Go(func() {
			if _, v := w.EnsureStream(snapshot("released")); v.Kind != hook.VerdictOK {
				t.Errorf("release %v", v)
			}
		})
		wg.Wait()
		w.Close()
		h := rec.Result().Header
		id := h.Get("Request-Id")
		if id != "held" && id != "released" {
			t.Fatal(h)
		}
		if h.Get("X-Godwit-Call-Id") != "call" || h.Get("X-Godwit-Policy") != "standard" || h.Get("X-Godwit-Model") != id+"-model" || h.Get("X-Godwit-Upstream-Model") != id+"-upstream" || h.Get("X-Godwit-Account") != id+"-account" {
			t.Fatal("torn identity snapshot", h)
		}
	}
}
