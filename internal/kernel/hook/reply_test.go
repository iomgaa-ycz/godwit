package hook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type writingIngress struct {
	*fakeIngress
	head string
}

func (wi writingIngress) OpenStream(_ context.Context, w http.ResponseWriter, _ *contract.Call) (contract.StreamWriter, error) {
	wi.opened++
	if wi.head != "" {
		_, wi.headErr = w.Write([]byte(wi.head))
	}
	return &writingStream{fakeStream: fakeStream{in: wi.fakeIngress}, w: w}, nil
}

type writingStream struct {
	fakeStream
	w http.ResponseWriter
}

func (s *writingStream) Event(_ context.Context, ev contract.Event) error {
	_, err := s.w.Write(ev.Raw)
	return err //nolint:wrapcheck
}

type tagRewrite struct {
	tag        string
	panicAt    int
	donePanics bool
	wrapPanics bool
	order      *[]string
}

type tagWriter struct {
	http.ResponseWriter
	r      *tagRewrite
	writes int
}

func (w *tagWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == w.r.panicAt {
		panic("rewrite writer")
	}
	return w.ResponseWriter.Write(append(append([]byte(nil), p...), w.r.tag...)) //nolint:wrapcheck
}

func (r *tagRewrite) WrapReply(_ context.Context, _ *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	if r.wrapPanics {
		panic("wrap")
	}
	return &tagWriter{ResponseWriter: w, r: r}, func() {
		*r.order = append(*r.order, r.tag)
		if r.donePanics {
			panic("done")
		}
	}
}

type replyFixture struct {
	g     *hook.Guard
	scope *hook.CallScope
	rec   *httptest.ResponseRecorder
	w     *hook.Writer
	ww    http.ResponseWriter
	order []string
	in    *fakeIngress
	open  hook.Verdict
}

func newReplyFixture(t *testing.T, rs ...*tagRewrite) *replyFixture {
	t.Helper()
	return newReplyFixtureHead(t, "", rs...)
}

func newReplyFixtureHead(t *testing.T, head string, rs ...*tagRewrite) *replyFixture {
	t.Helper()
	f := &replyFixture{rec: httptest.NewRecorder()}
	f.g, _ = newGuard()
	f.scope = newScope(t)
	parts := make([]hook.Part[contract.ReplyRewriter], len(rs))
	for i, r := range rs {
		r.order = &f.order
		parts[i] = hook.Part[contract.ReplyRewriter]{PluginID: r.tag, Impl: r}
	}
	var done func()
	f.ww, done = f.g.WrapReply(f.scope, parts, &contract.Call{}, f.rec)
	f.in = &fakeIngress{}
	f.w = f.g.NewWriter(f.scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: writingIngress{f.in, head}}, f.ww, &contract.Call{}, done, nil)
	f.open = f.w.OpenStream()
	if head == "" && f.open.Kind != hook.VerdictOK {
		t.Fatalf("OpenStream: %v (%v)", f.open.Kind, f.open.Err)
	}
	return f
}

func raw(class contract.EventClass, s string) contract.Event {
	return contract.Event{Class: class, Raw: []byte(s)}
}

func TestReplyRewriteOrder(t *testing.T) {
	f := newReplyFixture(t, &tagRewrite{tag: "a"}, &tagRewrite{tag: "b"})
	if v := f.w.WriteEvent(raw(contract.EventContent, "1|")); v.Kind != hook.VerdictOK {
		t.Fatalf("content: %v", v.Kind)
	}
	if v := f.w.WriteEvent(raw(contract.EventEnd, "2|")); v.Kind != hook.VerdictOK || !f.scope.HandedOver() {
		t.Fatalf("end: %v, handed over %v", v.Kind, f.scope.HandedOver())
	}

	if got := f.rec.Body.String(); got != "1|ab2|ab" {
		t.Errorf("caller got %q, want %q", got, "1|ab2|ab")
	}
	if len(f.order) != 2 || f.order[0] != "a" || f.order[1] != "b" {
		t.Errorf("done order %v, want [a b]", f.order)
	}

	s := newReplyFixture(t, &tagRewrite{tag: "a", wrapPanics: true}, &tagRewrite{tag: "b"})
	if v := s.w.WriteEvent(raw(contract.EventEnd, "1|")); v.Kind != hook.VerdictOK {
		t.Fatalf("end: %v", v.Kind)
	}
	if got := s.rec.Body.String(); got != "1|b" {
		t.Errorf("caller got %q, want %q", got, "1|b")
	}
	if n := cnt(s.g, hook.SlotTransform, "a", hook.EventFailOpen); n != 1 {
		t.Errorf("fail_open %d, want 1", n)
	}
}

func TestReplyRewritePanics(t *testing.T) {
	cases := []struct {
		name   string
		r      *tagRewrite
		body   string
		events []contract.Event
	}{
		{"writer", &tagRewrite{tag: "a", panicAt: 2}, "1|a", []contract.Event{raw(contract.EventContent, "1|"), raw(contract.EventContent, "2|")}},
		{"done", &tagRewrite{tag: "a", donePanics: true}, "1|a2|a", []contract.Event{raw(contract.EventContent, "1|"), raw(contract.EventEnd, "2|")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newReplyFixture(t, c.r)
			var v hook.Verdict
			for _, ev := range c.events {
				v = f.w.WriteEvent(ev)
			}
			if v.Kind != hook.VerdictInternal {
				t.Fatalf("verdict %v, want internal", v.Kind)
			}
			if o, _ := v.Outcome(); o.StatusCode() != 500 {
				t.Errorf("status %d, want 500", o.StatusCode())
			}
			if f.scope.HandedOver() {
				t.Error("handed over")
			}
			if n := cnt(f.g, hook.SlotTransform, "a", hook.EventPanic); n != 1 {
				t.Errorf("panic under the rewrite %d, want 1", n)
			}
			if n := cnt(f.g, hook.SlotIngress, "in", hook.EventWriteFailed); n != 0 {
				t.Errorf("ingress write failures %d, want 0", n)
			}

			f.w.WriteEvent(raw(contract.EventEnd, "3|"))
			if _, err := f.ww.Write([]byte("4|")); err == nil {
				t.Error("a write after the panic succeeded")
			}
			if got := f.rec.Body.String(); got != c.body {
				t.Errorf("caller got %q, want %q", got, c.body)
			}
		})
	}
}

func TestReplyRewritePanicInTheHead(t *testing.T) {
	f := newReplyFixtureHead(t, "head|", &tagRewrite{tag: "a", panicAt: 1})
	if f.open.Kind != hook.VerdictInternal {
		t.Fatalf("OpenStream verdict %v, want internal (%v)", f.open.Kind, f.open.Err)
	}
	if !f.w.Broken() {
		t.Error("the Writer is not broken")
	}
	if f.in.opened != 1 {
		t.Fatalf("the ingress opened %d writers, want 1", f.in.opened)
	}
	f.w.Close()
	f.w.Close()
	if f.in.closes != 1 {
		t.Errorf("Close called %d times, want 1", f.in.closes)
	}
	if got := f.rec.Body.String(); got != "" {
		t.Errorf("the caller got %q, want nothing", got)
	}
}

func TestReplyRewriteCannotFlush(t *testing.T) {
	f := newReplyFixture(t, &tagRewrite{tag: "x"})
	fl, ok := f.ww.(http.Flusher)
	if !ok {
		t.Fatal("the guarded writer is no http.Flusher")
	}
	fl.Flush()
	fl.Flush()
	if n := cnt(f.g, hook.SlotTransform, "x", hook.EventFlushFailed); n != 1 {
		t.Errorf("flush_failed %d, want 1 (counts %v)", n, f.g.Counts())
	}
}
