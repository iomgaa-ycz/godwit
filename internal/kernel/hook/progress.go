package hook

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type ResponseProgress struct {
	committed atomic.Bool
	last      atomic.Int64
	headers   atomic.Pointer[http.Header]
	record    bool
}

func TrackResponse(w http.ResponseWriter) (http.ResponseWriter, *ResponseProgress) {
	p := &ResponseProgress{}
	tracked := &responseTracker{ResponseWriter: w, progress: p}
	if _, ok := w.(http.Flusher); ok {
		return &flushingTracker{responseTracker: tracked}, p
	}
	return tracked, p
}

func (p *ResponseProgress) Committed() bool { return p.committed.Load() }

func (p *ResponseProgress) LastWrite() time.Time {
	if n := p.last.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func (p *ResponseProgress) commit(h http.Header) {
	if p.committed.CompareAndSwap(false, true) {
		p.last.Store(time.Now().UnixNano())
		if p.record {
			snapshot := make(http.Header)
			for name, values := range h {
				if strings.HasPrefix(strings.ToLower(name), "x-godwit-") {
					snapshot[name] = append([]string(nil), values...)
				}
			}
			p.headers.Store(&snapshot)
		}
	}
}

type responseTracker struct {
	http.ResponseWriter
	progress *ResponseProgress
}

func (w *responseTracker) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseTracker) WriteHeader(status int) {
	if status >= http.StatusOK {
		w.progress.commit(w.Header())
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseTracker) Write(b []byte) (int, error) {
	w.progress.commit(w.Header())
	n, err := w.ResponseWriter.Write(b)
	if n > 0 {
		w.progress.last.Store(time.Now().UnixNano())
	}
	return n, err //nolint:wrapcheck
}

func (w *responseTracker) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if !errors.Is(err, http.ErrNotSupported) {
		w.progress.commit(w.Header())
	}
	return err //nolint:wrapcheck
}

type flushingTracker struct{ *responseTracker }

func (w *flushingTracker) Flush() {
	w.progress.commit(w.Header())
	w.ResponseWriter.(http.Flusher).Flush()
}

func (p *ResponseProgress) EnableRecording() { p.record = true }
