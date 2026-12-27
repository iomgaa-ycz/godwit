package load

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	IngressChat      = "chat"
	IngressMessages  = "messages"
	IngressResponses = "responses"
)

const (
	TerminalDone        = "done"
	TerminalError       = "error"
	TerminalIncomplete  = "incomplete"
	TerminalEOF         = "eof"
	TerminalNetErr      = "neterr"
	TerminalCanceled    = "canceled"
	TerminalMalformed   = "malformed"
	TerminalBadTerminal = "bad_terminal"
	TerminalNonSSE      = "non_sse"
)

type Job struct {
	Name     string        `json:"name"`
	Ingress  string        `json:"ingress"`
	Project  string        `json:"project,omitempty"`
	Model    string        `json:"model"`
	Policy   string        `json:"policy,omitempty"`
	Deadline string        `json:"deadline,omitempty"`
	Session  string        `json:"session,omitempty"`
	Agents   int           `json:"agents"`
	ThinkMin time.Duration `json:"think_min"`
	ThinkMax time.Duration `json:"think_max"`
	From     time.Duration `json:"from"`
	Until    time.Duration `json:"until"`
	Calls    int           `json:"calls,omitempty"`
	Burst    bool          `json:"burst,omitempty"`
}

type Runner struct {
	base    string
	key     string
	run     string
	clock   *record.Clock
	out     *record.Writer
	intents *record.Writer
	seed    uint64
	client  *http.Client
	lastEnd atomic.Int64
}

func New(base, key, run string, clock *record.Clock, out, intents *record.Writer, seed uint64, conns int) *Runner {
	tr := &http.Transport{Proxy: nil, MaxIdleConns: conns, MaxIdleConnsPerHost: conns, IdleConnTimeout: 90 * time.Second, DisableCompression: true}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Runner{base: base, key: key, run: run, clock: clock, out: out, intents: intents, seed: seed, client: &http.Client{Transport: tr, CheckRedirect: noRedirect}}
}

func (r *Runner) since() int64 { return r.clock.Since() }

func (r *Runner) LastEnd() int64 { return r.lastEnd.Load() }

func (r *Runner) noteEnd(end int64) {
	for {
		cur := r.lastEnd.Load()
		if end <= cur || r.lastEnd.CompareAndSwap(cur, end) {
			return
		}
	}
}

func (r *Runner) Run(ctx context.Context, jobs []Job) {
	var wg sync.WaitGroup
	for _, j := range jobs {
		for a := range j.Agents {
			wg.Go(func() { r.agent(ctx, j, a) })
		}
	}
	wg.Wait()
	r.client.CloseIdleConnections()
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (r *Runner) agent(ctx context.Context, j Job, a int) {
	key := fmt.Sprintf("%s/%d", j.Name, a)
	draws := uint64(0)
	draw := func(span time.Duration) time.Duration {
		draws++
		return time.Duration(fakeup.Unit(r.seed, key, draws) * float64(span))
	}
	spread := func() time.Duration {
		if j.ThinkMax <= j.ThinkMin {
			return j.ThinkMin
		}
		return j.ThinkMin + draw(j.ThinkMax-j.ThinkMin)
	}
	first := j.From
	if !j.Burst {
		first += draw(max(j.ThinkMax, time.Millisecond))
	}
	if !sleep(ctx, first-time.Duration(r.since())) {
		return
	}
	session := j.Session
	if session == "" {
		session = fmt.Sprintf("%s-%d", j.Name, a)
	}
	for seq := 1; ; seq++ {
		now := r.since()
		if ctx.Err() != nil || time.Duration(now) >= j.Until || j.Calls > 0 && seq > j.Calls {
			return
		}
		marker := fakeup.Marker(r.run, j.Name, a, seq)
		r.intents.Put(record.Intent{Marker: marker, Job: j.Name, Agent: a, Seq: seq, Ingress: j.Ingress, Project: j.Project, Model: j.Model, Session: session, AtNS: now})
		line := r.call(ctx, j, a, seq, session, marker)
		r.noteEnd(line.EndNS)
		r.out.Put(line)
		if !sleep(ctx, spread()) {
			return
		}
	}
}

func Build(j Job, a, seq int, key, marker string) (string, []byte, http.Header) {
	prompt := fmt.Sprintf("%s job %s agent %d step %d: continue the task", marker, j.Name, a, seq)
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/json")
	var path string
	var body any
	switch j.Ingress {
	case IngressMessages:
		path = "/v1/messages"
		hdr.Set("x-api-key", key)
		hdr.Set("anthropic-version", "2023-06-01")
		body = map[string]any{"model": j.Model, "max_tokens": 512, "stream": true, "messages": []any{map[string]any{"role": "user", "content": prompt}}}
	case IngressResponses:
		path = "/v1/responses"
		hdr.Set("Authorization", "Bearer "+key)
		body = map[string]any{"model": j.Model, "stream": true, "input": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_text", "text": prompt}}}}}
	default:
		path = "/v1/chat/completions"
		hdr.Set("Authorization", "Bearer "+key)
		body = map[string]any{"model": j.Model, "stream": true, "messages": []any{map[string]any{"role": "user", "content": prompt}}}
	}
	b, _ := json.Marshal(body)
	return path, b, hdr
}

func (r *Runner) call(ctx context.Context, j Job, a, seq int, session, marker string) record.Client {
	line := record.Client{Marker: marker, Job: j.Name, Agent: a, Seq: seq, Ingress: j.Ingress, Project: j.Project, Model: j.Model, Session: session, Deadline: j.Deadline}
	path, body, hdr := Build(j, a, seq, r.key, marker)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+path, bytes.NewReader(body))
	if err != nil {
		line.Terminal, line.ClientErr = TerminalNetErr, err.Error()
		return line
	}
	req.Header = hdr
	req.Header.Set("x-session-id", session)
	if j.Project != "" {
		req.Header.Set("X-Godwit-Project", j.Project)
	}
	if j.Policy != "" {
		req.Header.Set("X-Godwit-Policy", j.Policy)
	}
	if j.Deadline != "" {
		req.Header.Set("X-Godwit-Deadline", j.Deadline)
	}
	line.StartNS = r.since()
	resp, err := r.client.Do(req)
	if err != nil {
		line.EndNS = r.since()
		line.Terminal, line.ClientErr = TerminalNetErr, err.Error()
		if ctx.Err() != nil {
			line.Terminal = TerminalCanceled
		}
		return line
	}
	defer func() { _ = resp.Body.Close() }()
	Read(&line, resp, r.since)
	return line
}

func Read(line *record.Client, resp *http.Response, since func() int64) {
	line.HeaderNS = since()
	line.Status = resp.StatusCode
	line.CallID = resp.Header.Get("X-Godwit-Call-Id")
	line.Account = resp.Header.Get("X-Godwit-Account")
	line.Outcome = resp.Header.Get("X-Godwit-Outcome")
	line.Policy = resp.Header.Get("X-Godwit-Policy")
	line.ProjectEcho = resp.Header.Get("X-Godwit-Project")
	if resp.StatusCode != http.StatusOK {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		line.EndNS = since()
		line.Bytes = int64(len(b))
		line.Terminal = TerminalError
		if err != nil {
			line.Terminal, line.ClientErr = TerminalNetErr, err.Error()
			return
		}
		line.ErrorCode, line.ErrorType, line.ErrorShape = errorOf(line.Ingress, b, false)
		return
	}
	if media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || media != "text/event-stream" {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		line.EndNS = since()
		line.Bytes = int64(len(b))
		line.Terminal = TerminalNonSSE
		return
	}
	readStream(line, resp.Body, since)
}

type stream struct {
	line     *record.Client
	event    string
	terminal bool
	pending  bool
	hasData  bool
	last     int64
}

func readStream(line *record.Client, body io.Reader, since func() int64) {
	rd := bufio.NewReaderSize(body, 32<<10)
	st := &stream{line: line, last: line.HeaderNS}
	var err error
	for {
		var raw []byte
		raw, err = rd.ReadBytes('\n')
		if len(raw) > 0 {
			now := since()
			if line.FirstByteNS == 0 {
				line.FirstByteNS = now
			}
			line.Bytes += int64(len(raw))
			st.line1(strings.TrimRight(string(raw), "\r\n"), now)
		}
		if err != nil {
			break
		}
	}
	line.EndNS = since()
	broken := err != nil && !errors.Is(err, io.EOF)
	switch {
	case line.Malformed > 0:
		line.Terminal = TerminalMalformed
	case broken && errors.Is(err, context.Canceled):
		line.Terminal = TerminalCanceled
	case broken:
		line.Terminal = TerminalNetErr
		line.ClientErr = err.Error()
	case st.pending && (line.Terminal == TerminalDone || line.Terminal == TerminalIncomplete || line.Terminal == TerminalError):
		line.Terminal = TerminalEOF
	case line.Terminal != "":
	default:
		line.Terminal = TerminalEOF
	}
}

func (st *stream) mark(now int64) {
	st.line.MaxGapNS = max(st.line.MaxGapNS, now-st.last)
	st.last = now
}

func (st *stream) line1(text string, now int64) {
	switch {
	case text == "":
		st.event, st.pending, st.hasData = "", false, false
	case strings.HasPrefix(text, ":"):
		st.mark(now)
		st.line.KeepaliveNS = append(st.line.KeepaliveNS, now)
	case strings.HasPrefix(text, "event:"):
		st.event, st.pending = strings.TrimSpace(strings.TrimPrefix(text, "event:")), true
	case strings.HasPrefix(text, "data:"):
		st.mark(now)
		if st.hasData {
			st.line.Malformed++
		}
		st.pending, st.hasData = true, true
		st.data(strings.TrimSpace(strings.TrimPrefix(text, "data:")), now)
	}
}

func (st *stream) finish(terminal string) {
	st.terminal = true
	st.line.Terminal = terminal
}

type frame struct {
	Type    string          `json:"type"`
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Delta    json.RawMessage `json:"delta"`
	Response struct {
		Status string          `json:"status"`
		Error  json.RawMessage `json:"error"`
	} `json:"response"`
}

func (st *stream) content(text string, now int64) {
	line := st.line
	line.ContentFrames++
	line.ContentBytes += len(text)
	if line.FirstContentNS == 0 {
		line.FirstContentNS = now
	}
}

func (st *stream) data(payload string, now int64) {
	line := st.line
	if st.terminal {
		line.Terminal = TerminalBadTerminal
		st.terminal = true
		return
	}
	if payload == "[DONE]" {
		if line.Ingress != IngressChat {
			st.finish(TerminalBadTerminal)
			return
		}
		st.finish(TerminalDone)
		return
	}
	var f frame
	if json.Unmarshal([]byte(payload), &f) != nil {
		line.Malformed++
		return
	}
	kind := f.Type
	if kind == "" {
		kind = st.event
	}
	switch line.Ingress {
	case IngressMessages:
		switch kind {
		case "content_block_delta":
			var d struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(f.Delta, &d)
			st.content(d.Text, now)
		case "message_stop":
			st.finish(TerminalDone)
		case "error":
			line.ErrorCode, line.ErrorType, line.ErrorShape = errorOf(IngressMessages, []byte(payload), true)
			st.finish(TerminalError)
		}
	case IngressResponses:
		switch kind {
		case "response.output_text.delta":
			var d struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal([]byte(payload), &d)
			st.content(d.Delta, now)
		case "response.completed":
			st.finish(TerminalDone)
		case "response.incomplete":
			st.finish(TerminalIncomplete)
		case "response.failed", "error":
			line.ErrorCode, line.ErrorType, line.ErrorShape = errorOf(IngressResponses, []byte(payload), true)
			st.finish(TerminalError)
		}
	default:
		if len(f.Error) > 0 && string(f.Error) != "null" {
			line.ErrorCode, line.ErrorType, line.ErrorShape = errorOf(IngressChat, []byte(payload), true)
			st.terminal = true
			line.Terminal = TerminalError
			return
		}
		if len(f.Choices) > 0 && f.Choices[0].Delta.Content != "" {
			st.content(f.Choices[0].Delta.Content, now)
		}
	}
}

type errorDetail struct {
	Type    *string `json:"type"`
	Message *string `json:"message"`
	Code    any     `json:"code"`
	Details struct {
		ErrorCode string `json:"error_code"`
	} `json:"details"`
}

func errorOf(ingress string, body []byte, inStream bool) (code, typ string, shape bool) {
	var top struct {
		Type     string          `json:"type"`
		Error    json.RawMessage `json:"error"`
		Response struct {
			Status string          `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(body, &top) != nil {
		return "", "", false
	}
	raw := top.Error
	if ingress == IngressResponses && inStream {
		raw = top.Response.Error
	}
	var e errorDetail
	if len(raw) == 0 || json.Unmarshal(raw, &e) != nil {
		return "", "", false
	}
	if e.Type != nil {
		typ = *e.Type
	}
	switch ingress {
	case IngressMessages:
		code = e.Details.ErrorCode
		shape = top.Type == "error" && e.Type != nil && e.Message != nil
	case IngressResponses:
		code, _ = e.Code.(string)
		if inStream {
			shape = top.Type == "response.failed" && top.Response.Status == "failed" && e.Message != nil
		} else {
			shape = e.Type != nil && e.Message != nil
		}
	default:
		code, _ = e.Code.(string)
		shape = e.Type != nil && e.Message != nil
	}
	return code, typ, shape
}
