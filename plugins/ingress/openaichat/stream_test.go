package openaichat

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func streamCall(model string) *contract.Call {
	return &contract.Call{ID: model, Model: model, Stream: true, IR: &chat.Request{Model: model, Stream: true, IncludeUsage: true}}
}

func scenario(word string, n, in, out int) []contract.Event {
	evs := []contract.Event{
		{Class: contract.EventMetadata, Payload: chat.Event{Kind: chat.KStart, MsgID: "id-" + word, Model: "up-" + word}},
	}
	for range n {
		evs = append(evs, contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "t-" + word}})
	}
	return append(evs,
		contract.Event{Class: contract.EventIrreversible, Payload: chat.Event{Kind: chat.KToolStart, ID: "call-" + word, Name: "f-" + word}},
		contract.Event{Class: contract.EventUsage, Payload: chat.Event{Kind: chat.KUsage, Usage: chat.Usage{Input: in, Output: out}}},
		contract.Event{Class: contract.EventEnd, Payload: chat.Event{Kind: chat.KStop, Stop: "stop"}},
	)
}

func checkScenario(t *testing.T, body, word string, n, in, out int) {
	t.Helper()
	ds := datas(t, body)
	if len(ds) != n+5 || ds[n+4] != "[DONE]" {
		t.Fatalf("stream %s: %d frames, want %d with [DONE] last: %q", word, len(ds), n+5, ds)
	}
	cs := chunks(t, ds)
	for i, c := range cs[:n+4] {
		if c.ID != "chatcmpl-id-"+word || c.Model != "up-"+word {
			t.Errorf("stream %s: chunk %d is of %s, %s", word, i, c.ID, c.Model)
		}
	}
	for i := 1; i <= n; i++ {
		if got := cs[i].Choices[0].Delta["content"]; got != "t-"+word {
			t.Errorf("stream %s: chunk %d has the text %v", word, i, got)
		}
	}
	tool := cs[n+1].Choices[0].Delta["tool_calls"].([]any)[0].(map[string]any)
	if tool["index"] != float64(0) || tool["id"] != "call-"+word || tool["function"].(map[string]any)["name"] != "f-"+word {
		t.Errorf("stream %s: the tool call is %v", word, tool)
	}
	if fr := cs[n+2].Choices[0].FinishReason; fr == nil || *fr != "stop" {
		t.Errorf("stream %s: finish chunk %+v", word, cs[n+2])
	}
	u := cs[n+3].Usage
	if u["prompt_tokens"] != float64(in) || u["completion_tokens"] != float64(out) || u["total_tokens"] != float64(in+out) {
		t.Errorf("stream %s: usage %v, want %d in and %d out", word, u, in, out)
	}
}

func TestStreamWritersAreIndependent(t *testing.T) {
	in := newIngress(bodyLimit)
	wa, wb := httptest.NewRecorder(), httptest.NewRecorder()
	a := openStream(t, in, wa, streamCall("model-a"))
	b := openStream(t, in, wb, streamCall("model-b"))
	ea, eb := scenario("a", 3, 7, 3), scenario("b", 5, 100, 50)

	for i := 0; i < max(len(ea), len(eb)); i++ {
		for _, p := range []struct {
			sw  contract.StreamWriter
			evs []contract.Event
		}{{a, ea}, {b, eb}} {
			if i < len(p.evs) {
				if err := p.sw.Event(context.Background(), p.evs[i]); err != nil {
					t.Fatalf("event %d: %v", i, err)
				}
			}
		}
	}
	a.Close()
	b.Close()
	checkScenario(t, wa.Body.String(), "a", 3, 7, 3)
	checkScenario(t, wb.Body.String(), "b", 5, 100, 50)
}

func TestStreamWritersConcurrent(t *testing.T) {
	in := newIngress(bodyLimit)
	const streams = 12
	var wg sync.WaitGroup
	for g := range streams {
		wg.Go(func() {
			word := fmt.Sprintf("s%d", g)
			w := httptest.NewRecorder()
			sw, err := in.OpenStream(context.Background(), w, streamCall("model-"+word))
			if err != nil {
				t.Errorf("%s: OpenStream: %v", word, err)
				return
			}
			defer sw.Close()
			for _, ev := range scenario(word, 40, 10*(g+1), g+1) {
				if err := sw.Event(context.Background(), ev); err != nil {
					t.Errorf("%s: Event: %v", word, err)
					return
				}
			}
			checkScenario(t, w.Body.String(), word, 40, 10*(g+1), g+1)
		})
	}
	wg.Wait()
}

func TestClosedStreamIsNotReferenced(t *testing.T) {
	in := newIngress(bodyLimit)
	var (
		weakWriter weak.Pointer[streamWriter]
		weakCall   weak.Pointer[contract.Call]
		held       contract.StreamWriter
		heldCall   *contract.Call
	)
	func() {
		heldCall = streamCall("model-x")
		held = openStream(t, in, httptest.NewRecorder(), heldCall)
		if err := held.Event(context.Background(), contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "x"}}); err != nil {
			t.Fatal(err)
		}
		held.Close()
		weakWriter = weak.Make(held.(*streamWriter))
		weakCall = weak.Make(heldCall)
	}()

	runtime.GC()
	if weakWriter.Value() == nil || weakCall.Value() == nil {
		t.Fatal("control: the writer or the call was collected while the test holds them")
	}
	runtime.KeepAlive(held)
	runtime.KeepAlive(heldCall)
	held, heldCall = nil, nil

	for range 10 {
		runtime.GC()
		if weakWriter.Value() == nil && weakCall.Value() == nil {
			return
		}
	}
	t.Errorf("after Close and the test letting go, the writer is kept: %v, the call is kept: %v",
		weakWriter.Value() != nil, weakCall.Value() != nil)
}

func TestNoTableKeyedByCall(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.MapType:

				key := n.Key
				if star, ok := key.(*ast.StarExpr); ok {
					key = star.X
				}
				if sel, ok := key.(*ast.SelectorExpr); ok && sel.Sel.Name == "Call" {
					t.Errorf("%s: a map keyed by the call", fset.Position(n.Pos()))
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "AfterFunc" {
					t.Errorf("%s: a clean-up tied to a context", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
}

func TestOpenStreamNeedsACall(t *testing.T) {
	in := newIngress(bodyLimit)
	var _ contract.StreamIngress = in
	w := httptest.NewRecorder()
	sw, err := in.OpenStream(context.Background(), w, nil)
	if err == nil || sw != nil {
		t.Fatalf("OpenStream with no call gave %v, %v", sw, err)
	}
	if w.Flushed || w.Body.Len() != 0 || len(w.Header()) != 0 {
		t.Error("OpenStream wrote something though it failed")
	}
}

func TestOwnHeadersReplaceTheUpstreams(t *testing.T) {
	upstream := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h := w.Header()
		h.Set("Cache-Control", "max-age=60")
		h.Set("Content-Type", "text/plain")
		h.Set("Connection", "close")
		h.Set("X-Accel-Buffering", "yes")
		h.Set("X-Request-Id", "up-1")
		return w
	}
	check := func(t *testing.T, got http.Header, want map[string]string) {
		t.Helper()
		for name, v := range want {
			if vs := got.Values(name); len(vs) != 1 || vs[0] != v {
				t.Errorf("%s is %q, want only %q", name, vs, v)
			}
		}
	}
	in := newIngress(bodyLimit)

	t.Run("stream", func(t *testing.T) {
		w := upstream()
		openStream(t, in, w, callFor(false))
		check(t, w.Result().Header, map[string]string{
			"Cache-Control":     "no-cache",
			"Content-Type":      "text/event-stream; charset=utf-8",
			"Connection":        "keep-alive",
			"X-Accel-Buffering": "no",
			"X-Request-Id":      "up-1",
		})
	})
	t.Run("result", func(t *testing.T) {
		w := upstream()
		if err := in.WriteResult(context.Background(), w, callFor(false), &contract.Result{Payload: chat.Result{Stop: "stop"}}); err != nil {
			t.Fatal(err)
		}
		check(t, w.Result().Header, map[string]string{"Content-Type": "application/json", "Cache-Control": "max-age=60", "X-Request-Id": "up-1"})
	})
	t.Run("outcome", func(t *testing.T) {
		w := upstream()
		w.Header().Set("Retry-After", "99")
		o := contract.Outcome{Kind: contract.OutcomeExhausted, RetryAfter: 1500 * time.Millisecond}
		if err := in.WriteOutcome(context.Background(), w, o); err != nil {
			t.Fatal(err)
		}

		check(t, w.Result().Header, map[string]string{"Content-Type": "application/json", "Retry-After": "2", "X-Request-Id": "up-1"})
	})
	t.Run("outcome without a retry-after of its own", func(t *testing.T) {
		w := upstream()
		w.Header().Set("Retry-After", "99")
		if err := in.WriteOutcome(context.Background(), w, contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429}); err != nil {
			t.Fatal(err)
		}

		check(t, w.Result().Header, map[string]string{"Content-Type": "application/json", "Retry-After": "99"})
	})
}
