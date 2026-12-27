package admission

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type result struct {
	permit *Permit
	err    error
	when   time.Time
}

func start(ctx context.Context, tbl *Table, id string, lim Limits) <-chan result {
	ch := make(chan result, 1)
	go func() {
		p, err := tbl.Admit(ctx, id, lim)
		ch <- result{permit: p, err: err, when: time.Now()}
	}()
	synctest.Wait()
	return ch
}

func poll(ch <-chan result) (result, bool) {
	select {
	case r := <-ch:
		return r, true
	default:
		return result{}, false
	}
}

func admitted(t *testing.T, tbl *Table, id string, lim Limits) *Permit {
	t.Helper()
	r, ok := poll(start(t.Context(), tbl, id, lim))
	if !ok || r.err != nil {
		t.Fatalf("Admit(%s) was not admitted at once: done=%v err=%v", id, ok, r.err)
	}
	return r.permit
}

func waiting(t *testing.T, ch <-chan result, what string) {
	t.Helper()
	if r, ok := poll(ch); ok {
		t.Fatalf("%s should be waiting, but it ended: err=%v", what, r.err)
	}
}

func granted(t *testing.T, ch <-chan result, what string) *Permit {
	t.Helper()
	r, ok := poll(ch)
	if !ok || r.err != nil {
		t.Fatalf("%s should be admitted: done=%v err=%v", what, ok, r.err)
	}
	return r.permit
}

func rejected(t *testing.T, ch <-chan result, what string) (*Rejected, time.Time) {
	t.Helper()
	r, ok := poll(ch)
	if !ok {
		t.Fatalf("%s is still waiting, want Rejected", what)
	}
	var rej *Rejected
	if !errors.As(r.err, &rej) {
		t.Fatalf("%s ended with %v, want *Rejected", what, r.err)
	}
	return rej, r.when
}

func counts(t *testing.T, tbl *Table, id string, busy, wait int) {
	t.Helper()
	if b, w := tbl.Busy(id), tbl.Waiting(id); b != busy || w != wait {
		t.Fatalf("lane %s: busy=%d waiting=%d, want busy=%d waiting=%d", id, b, w, busy, wait)
	}
}
