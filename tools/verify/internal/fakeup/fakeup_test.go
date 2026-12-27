package fakeup

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func liveOn(s *Server, account string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.live[account])
}

func TestKillNamesAndMarksExactlyTheStreamsItCut(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	w, err := record.Create(root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	clock.Start(time.Now())
	s := New(clock, 1, w, Mode{Chunks: 30, Gap: 100 * time.Millisecond})
	s.Register("slow", "key-slow", "m")
	s.Register("late", "key-late", "m")
	s.Register("calm", "key-calm", "m")
	s.Set("late", Mode{TTFT: time.Minute})
	s.Set("calm", Mode{Chunks: 2})
	srv := httptest.NewServer(s)
	ask := func(key string) *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"@@vfy:0000abcd:j:0:1@@"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	calm := ask("key-calm")
	_, _ = io.Copy(io.Discard, calm.Body)
	_ = calm.Body.Close()
	slow := ask("key-slow")
	frames := 0
	sc := bufio.NewScanner(slow.Body)
	for frames < 3 && sc.Scan() {
		if strings.HasPrefix(sc.Text(), "data:") {
			frames++
		}
	}
	lateReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	lateReq.Header.Set("Authorization", "Bearer key-late")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := srv.Client().Do(lateReq); err == nil {
			_ = resp.Body.Close()
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); liveOn(s, "late") == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the held stream never started")
		}
	}
	if got := s.Kill("slow"); !slices.Equal(got, []string{"up-2"}) {
		t.Fatalf("kill of slow named %v", got)
	}
	if got := s.Kill("late"); !slices.Equal(got, []string{"up-3"}) {
		t.Fatalf("kill of late named %v", got)
	}
	if got := s.Kill("calm"); len(got) != 0 {
		t.Fatalf("kill of an idle account named %v", got)
	}
	_, _ = io.Copy(io.Discard, slow.Body)
	_ = slow.Body.Close()
	<-done
	srv.Close()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := record.Read[record.Upstream](root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]record.Upstream{}
	for _, l := range lines {
		by[l.RequestID] = l
	}
	if c := by["up-1"]; c.CutByUs || c.CutByKill || c.ContentFrames != 2 || c.LastNS == 0 {
		t.Fatalf("clean stream %+v", c)
	}
	if c := by["up-2"]; !c.CutByUs || !c.CutByKill || c.Status != 200 || c.ContentFrames < 2 || c.ContentFrames >= 30 || c.FirstNS == 0 {
		t.Fatalf("stream cut after content %+v", c)
	}
	if c := by["up-3"]; !c.CutByUs || !c.CutByKill || c.Status != 0 || c.ContentFrames != 0 || c.FirstNS != 0 {
		t.Fatalf("stream cut before content %+v", c)
	}
}

type killingWriter struct {
	*httptest.ResponseRecorder
	kill   func() []string
	last   string
	killed bool
	named  []string
	after  int
}

func (k *killingWriter) Write(p []byte) (int, error) {
	if k.killed && len(p) > 0 {
		k.after++
	}
	if _, err := k.ResponseRecorder.Write(p); err != nil {
		return 0, fmt.Errorf("record frame: %w", err)
	}
	if string(p) == k.last {
		k.killed, k.named = true, k.kill()
	}
	return len(p), nil
}

func (k *killingWriter) WriteString(s string) (int, error) { return k.Write([]byte(s)) }

func TestKillAfterTheLastDeltaStillCutsTheStream(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	w, err := record.Create(root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	clock.Start(time.Now())
	s := New(clock, 1, w, Mode{Chunks: 2})
	s.Register("calm", "key-calm", "m")
	last := (&encoder{proto: "chat", id: "up-1", model: "m"}).delta(1)
	kw := &killingWriter{ResponseRecorder: httptest.NewRecorder(), last: last, kill: func() []string { return s.Kill("calm") }}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true}`))
	req.Header.Set("Authorization", "Bearer key-calm")
	func() {
		defer func() {
			if err, _ := recover().(error); !errors.Is(err, http.ErrAbortHandler) {
				t.Fatalf("handler ended with %v, want an aborted stream", err)
			}
		}()
		s.ServeHTTP(kw, req)
	}()
	if !slices.Equal(kw.named, []string{"up-1"}) || kw.after != 0 {
		t.Fatalf("kill named %v and %d frame(s) followed it", kw.named, kw.after)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := record.Read[record.Upstream](root, "upstream.jsonl")
	if err != nil || len(lines) != 1 || !lines[0].CutByUs || !lines[0].CutByKill || lines[0].ContentFrames != 2 {
		t.Fatalf("record %+v, %v", lines, err)
	}
}

func TestEveryRowRecordsTheOrdinalAndModeOfItsDraw(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	w, err := record.Create(root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	clock.Start(time.Now())
	base := Mode{Chunks: 4, P429: 0.2, P5xx: 0.2, PDrop: 0.2}
	s := New(clock, 7, w, base)
	s.Register("a", "key-a", "m")
	s.Register("b", "key-b", "m")
	ask := func(key string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true}`))
		req.Header.Set("Authorization", "Bearer "+key)
		defer func() {
			if v := recover(); v != nil {
				if err, _ := v.(error); !errors.Is(err, http.ErrAbortHandler) {
					t.Fatalf("handler panicked with %v", v)
				}
			}
		}()
		s.ServeHTTP(rec, req)
		return rec
	}
	if New(clock, 7, w, Mode{}).base != Base(Mode{}) {
		t.Fatal("the fixture serves an unfilled base mode")
	}
	fixed := Mode{Kind: KindErr5xx, Status: 529}
	for i := range 40 {
		if i == 20 {
			s.Set("a", fixed)
		}
		ask("key-a")
		if i%2 == 0 {
			ask("key-b")
		}
	}
	hint := Mode{Kind: KindRate429, RetryAfter: 90}
	s.Set("b", hint)
	if got := ask("key-b").Header().Get("Retry-After"); got != "90" {
		t.Fatalf("a 429 under %+v said Retry-After %q", hint, got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := record.Read[record.Upstream](root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	next, faults := map[string]uint64{}, map[string]bool{}
	for _, l := range lines {
		if l.Draw == nil || l.Draw.Ordinal != next[l.Account] {
			t.Fatalf("%s on %s: draw %+v, want ordinal %d", l.RequestID, l.Account, l.Draw, next[l.Account])
		}
		want := Base(base)
		switch {
		case l.Account == "a" && l.Draw.Ordinal >= 20:
			want = Effective(Base(base), fixed)
		case l.Account == "b" && l.Draw.Ordinal == 20:
			want = Effective(Base(base), hint)
		}
		if l.Draw.Mode != want || l.Fault != Pick(7, l.Account, l.Draw.Ordinal, want) {
			t.Fatalf("%s on %s: mode %+v fault %s, want mode %+v fault %s", l.RequestID, l.Account, l.Draw.Mode, l.Fault, want, Pick(7, l.Account, l.Draw.Ordinal, want))
		}
		switch l.Fault {
		case KindErr5xx:
			if l.Status != ErrorStatus(want) {
				t.Fatalf("%s answered %d under %+v", l.RequestID, l.Status, want)
			}
		case KindOK, KindDropMid:
			if f := Frames(l.Fault, true, want); l.ContentFrames != f || l.ContentBytes != Bytes(f) || l.CutByUs != (l.Fault == KindDropMid) {
				t.Fatalf("%s sent %d frames, %d bytes, cut %v; Frames and Bytes say %d and %d", l.RequestID, l.ContentFrames, l.ContentBytes, l.CutByUs, f, Bytes(f))
			}
		case KindRate429:
			if l.Status != 429 {
				t.Fatalf("%s answered %d", l.RequestID, l.Status)
			}
		}
		faults[l.Fault] = true
		next[l.Account]++
	}
	if next["a"] != 40 || next["b"] != 21 || len(faults) != 4 {
		t.Fatalf("ordinals reached %v, faults seen %v", next, faults)
	}
}

func TestPickReproducesTheReviewedDraws(t *testing.T) {
	if got := Pick(20261225, "a5", 115, Mode{P5xx: 0.01}); got != KindErr5xx {
		t.Fatalf("demo a5 draw 116 gave %s", got)
	}
	if got := Pick(7, "s2", 2, Mode{P429: 0.005, P5xx: 0.005}); got != KindErr5xx {
		t.Fatalf("smoke s2 draw 3 gave %s", got)
	}
	if got := Pick(7, "s2", 2, Mode{Kind: KindHang, P5xx: 1}); got != KindHang {
		t.Fatalf("a fixed kind gave %s", got)
	}
	if got := Pick(7, "s2", 2, Mode{Kind: KindOK, P5xx: 1}); got != KindErr5xx {
		t.Fatalf("an explicit ok mode did not draw: %s", got)
	}
	base := Mode{TTFT: time.Second, Gap: 2 * time.Millisecond, Chunks: 4, P5xx: 0.5}
	if got := Effective(base, Mode{Kind: KindDead}); got != (Mode{Kind: KindDead, TTFT: time.Second, Gap: 2 * time.Millisecond, Chunks: 4}) {
		t.Fatalf("effective mode %+v", got)
	}
	if got := Effective(base, Mode{TTFT: 3 * time.Second, Chunks: 9}); got.TTFT != 3*time.Second || got.Chunks != 9 || got.Gap != base.Gap || got.P5xx != 0 {
		t.Fatalf("effective mode keeps its own values: %+v", got)
	}
	if Base(Mode{}).Chunks != 20 || Base(Mode{Chunks: 3}).Chunks != 3 {
		t.Fatal("base chunks")
	}
	if RetryAfter(Mode{}) != 5 || RetryAfter(Mode{RetryAfter: 15}) != 15 || ErrorStatus(Mode{}) != http.StatusServiceUnavailable || Frames(KindDropMid, true, Mode{Chunks: 1}) != 1 || Frames(KindDropBefore, false, Mode{Chunks: 3}) != 3 || Frames(KindDropBefore, true, Mode{Chunks: 3}) != 0 || Frames(KindEmpty, true, Mode{Chunks: 3}) != 0 || Frames(KindEmpty, false, Mode{Chunks: 3}) != 0 || Bytes(2) != len("w0 w1 ") {
		t.Fatal("helper values")
	}
}

func TestAdmissionRegistersTheStreamBeforeAKillCanRun(t *testing.T) {
	s := New(record.NewClock(time.Now()), 1, nil, Mode{Chunks: 1})
	_, fault, _, kill := s.begin("calm", 7)
	if fault != KindOK || kill == nil {
		t.Fatalf("admission gave fault %q and watch %v", fault, kill)
	}
	if ids := s.Kill("calm"); !slices.Equal(ids, []string{RequestID(7)}) {
		t.Fatalf("kill named %v, want the admitted stream", ids)
	}
	select {
	case <-kill:
	default:
		t.Fatal("the admitted stream was not cut")
	}
	if _, fault, _, kill = s.begin("calm", 8); fault != KindDead || kill != nil {
		t.Fatalf("after the kill: fault %q and watch %v", fault, kill)
	}
}

type closeFails struct{ *httptest.ResponseRecorder }

func (c closeFails) WriteString(s string) (int, error) {
	if strings.Contains(s, "[DONE]") {
		return 0, io.ErrClosedPipe
	}
	n, err := c.ResponseRecorder.WriteString(s)
	if err != nil {
		return n, fmt.Errorf("record frame: %w", err)
	}
	return n, nil
}

func TestAGatewayThatLeavesBeforeTheFinalFrameLeavesNoLastTime(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	w, err := record.Create(root, "upstream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	clock.Start(time.Now())
	s := New(clock, 1, w, Mode{Chunks: 2})
	s.Register("calm", "key-calm", "m")
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true}`))
	req.Header.Set("Authorization", "Bearer key-calm")
	s.ServeHTTP(closeFails{httptest.NewRecorder()}, req)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := record.Read[record.Upstream](root, "upstream.jsonl")
	if err != nil || len(lines) != 1 || !lines[0].GoneEarly || lines[0].LastNS != 0 || lines[0].ContentFrames != 2 {
		t.Fatalf("record %+v, %v", lines, err)
	}
}
