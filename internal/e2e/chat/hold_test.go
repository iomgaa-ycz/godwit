package chat_test

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestHeldThinkingDisconnectFailsOverWithoutLeakingFrames(t *testing.T) {
	const head = "data: {\"id\":\"failed\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"}}]}\n\n"
	const thought = "data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"discarded\"}}]}\n\n"
	first := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		sse(w, head)
		time.Sleep(time.Second)
		writeFrames(w, thought)
	})
	const good = "data: {\"id\":\"winner\",\"model\":\"claude-x\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	second := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, good) })
	a1, a2 := account1("a1", first.base(), upKey), account1("a2", second.base(), upKey)
	a1.UpstreamNames = map[string]string{model: "claude-x"}
	a2.UpstreamNames = map[string]string{model: "claude-x"}
	w := worldOn(t, first, options{accounts: []account.Account{a1, a2}})
	got := w.call(request(true, ""))
	if got.status != 200 || string(got.body) != good || first.count() != 1 || second.count() != 1 {
		t.Fatalf("status=%d first=%d second=%d body=%q", got.status, first.count(), second.count(), got.body)
	}
	w.wantFailures()
}

func TestThinkingReachesCallerBeforeContent(t *testing.T) {
	thoughtRead := make(chan struct{})
	const thought = "data: {\"id\":\"reply\",\"model\":\"glm-x\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"early thought\"}}]}\n\n"
	const tail = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		sse(w, thought)
		select {
		case <-thoughtRead:
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Second):
			t.Error("thinking stayed held until content")
			return
		}
		writeFrames(w, tail)
	})
	a := account1("a1", u.base(), upKey)
	a.UpstreamNames = map[string]string{model: "glm-x"}
	w := worldOn(t, u, options{accounts: []account.Account{a, account1("a2", u.base(), upKey)}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := w.post(ctx, request(true, ""))
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	r := bufio.NewReader(res.Body)
	prefix := readUntil(t, r, "early thought")
	if strings.Contains(prefix, "answer") {
		t.Fatal("content arrived before thought acknowledgement")
	}
	close(thoughtRead)
	suffix := w.readAll(&http.Response{StatusCode: res.StatusCode, Header: res.Header, Body: structReaderCloser{r}})
	if prefix+string(suffix.body) != thought+tail {
		t.Fatalf("unexpected response bytes")
	}
	w.wantFailures()
}

type structReaderCloser struct{ *bufio.Reader }

func (structReaderCloser) Close() error { return nil }
