package fakeup

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	KindOK         = "ok"
	KindRate429    = "rate429"
	KindErr5xx     = "err5xx"
	KindDead       = "dead"
	KindHang       = "hang"
	KindDropBefore = "drop_before"
	KindDropMid    = "drop_mid"
	KindEmpty      = "empty"
	KindBodyError  = "body_error"
	KindUnknownKey = "unknown_key"
	KindUnknownURL = "unknown_path"
)

var markerPattern = regexp.MustCompile(`@@vfy:[0-9a-f]{8}:[a-z0-9-]+:[0-9]+:[0-9]+@@`)

func Marker(run, job string, agent, seq int) string {
	return fmt.Sprintf("@@vfy:%s:%s:%d:%d@@", run, job, agent, seq)
}

func markerOf(body []byte) string { return string(markerPattern.Find(body)) }

type Mode = record.Mode

func Base(m Mode) Mode {
	if m.Chunks == 0 {
		m.Chunks = 20
	}
	return m
}

func Effective(base, m Mode) Mode {
	if m.TTFT == 0 {
		m.TTFT = base.TTFT
	}
	if m.Gap == 0 {
		m.Gap = base.Gap
	}
	if m.Chunks == 0 {
		m.Chunks = base.Chunks
	}
	return m
}

func Seeded(m Mode) bool { return m.Kind == "" || m.Kind == KindOK }

func Pick(seed uint64, account string, n uint64, m Mode) string {
	if !Seeded(m) {
		return m.Kind
	}
	u := Unit(seed, account, n)
	switch {
	case u < m.P429:
		return KindRate429
	case u < m.P429+m.P5xx:
		return KindErr5xx
	case u < m.P429+m.P5xx+m.PDrop:
		return KindDropMid
	}
	return KindOK
}

func RetryAfter(m Mode) int {
	if m.RetryAfter == 0 {
		return 5
	}
	return m.RetryAfter
}

func ErrorStatus(m Mode) int {
	if m.Status == 0 {
		return http.StatusServiceUnavailable
	}
	return m.Status
}

func Frames(fault string, stream bool, m Mode) int {
	switch {
	case fault == KindEmpty:
		return 0
	case !stream:
		return m.Chunks
	case fault == KindDropBefore:
		return 0
	case fault == KindDropMid:
		return min(m.Chunks, max(1, m.Chunks/2))
	}
	return m.Chunks
}

func Bytes(frames int) int { return len(text(frames)) }

type Server struct {
	clock  *record.Clock
	seed   uint64
	out    *record.Writer
	base   Mode
	seq    atomic.Int64
	mu     sync.Mutex
	keys   map[string]string
	models map[string][]string
	modes  map[string]Mode
	counts map[string]uint64
	live   map[string]map[int64]chan struct{}
}

func New(clock *record.Clock, seed uint64, out *record.Writer, base Mode) *Server {
	return &Server{
		clock: clock, seed: seed, out: out, base: Base(base),
		keys: map[string]string{}, models: map[string][]string{}, modes: map[string]Mode{}, counts: map[string]uint64{}, live: map[string]map[int64]chan struct{}{},
	}
}

func (s *Server) Register(account, credential string, models ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[credential] = account
	s.models[account] = models
}

type listed struct {
	ID          string `json:"id"`
	Object      string `json:"object"`
	Type        string `json:"type"`
	OwnedBy     string `json:"owned_by"`
	DisplayName string `json:"display_name"`
	CreatedAt   string `json:"created_at"`
}

func (s *Server) listModels(w http.ResponseWriter, account string) {
	s.mu.Lock()
	names := s.models[account]
	s.mu.Unlock()
	data := make([]listed, len(names))
	slugs := make([]map[string]any, len(names))
	for i, n := range names {
		data[i] = listed{ID: n, Object: "model", Type: "model", OwnedBy: "fake-upstream", DisplayName: n, CreatedAt: "2026-01-01T00:00:00Z"}
		slugs[i] = map[string]any{"slug": n, "visibility": "list", "priority": i}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "models": slugs, "has_more": false})
}

func (s *Server) Set(account string, m Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modes[account] = m
}

func (s *Server) Reset(account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.modes, account)
}

func RequestID(seq int64) string { return "up-" + strconv.FormatInt(seq, 10) }

func (s *Server) Kill(account string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modes[account] = Mode{Kind: KindDead}
	seqs := make([]int64, 0, len(s.live[account]))
	for seq, ch := range s.live[account] {
		close(ch)
		seqs = append(seqs, seq)
	}
	delete(s.live, account)
	slices.Sort(seqs)
	ids := make([]string, len(seqs))
	for i, seq := range seqs {
		ids[i] = RequestID(seq)
	}
	return ids
}

func (s *Server) now() int64 { return s.clock.Since() }

func Unit(seed uint64, key string, n uint64) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	x := seed ^ h.Sum64() ^ (n * 0x9e3779b97f4a7c15)
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return float64(x>>11) / float64(uint64(1)<<53)
}

func (s *Server) begin(account string, seq int64) (Mode, string, uint64, chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.modes[account]
	if !ok {
		m = s.base
	}
	m = Effective(s.base, m)
	n := s.counts[account]
	s.counts[account] = n + 1
	fault := Pick(s.seed, account, n, m)
	switch fault {
	case KindDead, KindRate429, KindErr5xx:
		return m, fault, n, nil
	}
	kill := make(chan struct{})
	if s.live[account] == nil {
		s.live[account] = map[int64]chan struct{}{}
	}
	s.live[account][seq] = kill
	return m, fault, n, kill
}

func (s *Server) release(account string, seq int64, kill chan struct{}) bool {
	if kill == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.live[account], seq)
	select {
	case <-kill:
		return true
	default:
		return false
	}
}

func (s *Server) settle(line *record.Upstream, kill chan struct{}) {
	if s.release(line.Account, line.Seq, kill) {
		panic(cut{})
	}
}

func protocolOf(path string) string {
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return "chat"
	case strings.HasSuffix(path, "/v1/messages"):
		return "messages"
	case strings.HasSuffix(path, "/responses"):
		return "responses"
	}
	return ""
}

func (s *Server) accountOf(r *http.Request) string {
	cred := strings.TrimSpace(r.Header.Get("x-api-key"))
	if cred == "" {
		cred = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys[cred]
}

type parsed struct {
	model   string
	stream  bool
	chained bool
}

func parse(body []byte) parsed {
	var p struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &p)
	chained := len(p.Messages) > 0 && p.Messages[len(p.Messages)-1].Role == "assistant"
	return parsed{model: p.Model, stream: p.Stream, chained: chained}
}

type cut struct{}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	arrive := s.now()
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		s.listModels(w, s.accountOf(r))
		return
	}
	account := s.accountOf(r)
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	req := parse(body)
	seq := s.seq.Add(1)
	line := record.Upstream{Seq: seq, RequestID: RequestID(seq), Marker: markerOf(body), Account: account, Protocol: protocolOf(r.URL.Path), Model: req.model, Stream: req.stream, Chained: req.chained, ArriveNS: arrive}
	aborted := false
	defer func() {
		line.EndNS = s.now()
		s.out.Put(line)
		if aborted {
			panic(http.ErrAbortHandler)
		}
	}()
	switch {
	case err != nil:
		line.Fault, line.BodyErr, line.LastNS = KindBodyError, err.Error(), s.now()
		return
	case line.Protocol == "" || r.Method != http.MethodPost:
		line.Fault, line.Status, line.LastNS = KindUnknownURL, http.StatusNotFound, s.now()
		http.NotFound(w, r)
		return
	}
	w.Header().Set("x-request-id", line.RequestID)
	if account == "" {
		line.Fault, line.Status, line.LastNS = KindUnknownKey, http.StatusUnauthorized, s.now()
		writeError(w, line.Protocol, http.StatusUnauthorized, "auth")
		return
	}
	m, fault, n, kill := s.begin(account, seq)
	line.Fault, line.Draw = fault, &record.Draw{Ordinal: n, Mode: m}
	defer func() {
		v := recover()
		if _, ok := v.(cut); v != nil && !ok {
			panic(v)
		}
		killed := s.release(account, seq, kill)
		if v != nil || killed {
			line.CutByUs, line.CutByKill, line.LastNS, aborted = true, killed, s.now(), v != nil
		}
	}()
	proto := line.Protocol
	switch fault {
	case KindDead:
		line.Status, line.LastNS = http.StatusUnauthorized, s.now()
		writeError(w, proto, http.StatusUnauthorized, "auth")
	case KindRate429:
		w.Header().Set("Retry-After", strconv.Itoa(RetryAfter(m)))
		line.Status, line.LastNS = http.StatusTooManyRequests, s.now()
		writeError(w, proto, http.StatusTooManyRequests, "rate")
	case KindErr5xx:
		status := ErrorStatus(m)
		line.Status, line.LastNS = status, s.now()
		writeError(w, proto, status, "server")
	case KindHang:
		select {
		case <-kill:
			panic(cut{})
		case <-r.Context().Done():
			line.GoneEarly = true
		}
	default:
		s.stream(w, r, &line, proto, req, m, fault, kill)
	}
}

func (s *Server) wait(r *http.Request, kill chan struct{}, d time.Duration, line *record.Upstream) bool {
	if d <= 0 {
		select {
		case <-kill:
			panic(cut{})
		default:
			return true
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-kill:
		panic(cut{})
	case <-r.Context().Done():
		line.GoneEarly = true
		return false
	}
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, line *record.Upstream, proto string, req parsed, m Mode, fault string, kill chan struct{}) {
	enc := encoder{proto: proto, id: line.RequestID, model: req.model}
	if !s.wait(r, kill, m.TTFT, line) {
		return
	}
	chunks := m.Chunks
	if fault == KindEmpty {
		chunks = 0
	}
	if !req.stream {
		s.settle(line, kill)
		line.Status, line.FirstNS = http.StatusOK, s.now()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if _, err := io.WriteString(w, enc.whole(chunks)); err != nil {
			line.GoneEarly = true
			return
		}
		line.LastNS, line.ContentBytes, line.ContentFrames = s.now(), len(text(chunks)), chunks
		return
	}
	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	line.Status = http.StatusOK
	if !s.put(w, fl, line, enc.open()) {
		return
	}
	for i := range chunks {
		if fault == KindDropBefore && i == 0 || fault == KindDropMid && i == max(1, chunks/2) {
			panic(cut{})
		}
		if i == 0 {
			line.FirstNS = s.now()
		}
		if !s.put(w, fl, line, enc.delta(i)) {
			return
		}
		line.ContentBytes += len(token(i))
		line.ContentFrames++
		if i < chunks-1 && !s.wait(r, kill, m.Gap, line) {
			return
		}
	}
	if fault == KindDropBefore || fault == KindDropMid {
		panic(cut{})
	}
	s.settle(line, kill)
	line.LastNS = s.now()
	if !s.put(w, fl, line, enc.close(chunks)) {
		line.LastNS = 0
	}
}

func (s *Server) put(w http.ResponseWriter, fl http.Flusher, line *record.Upstream, frames string) bool {
	if _, err := io.WriteString(w, frames); err != nil {
		line.GoneEarly = true
		return false
	}
	if fl != nil {
		fl.Flush()
	}
	return true
}

func writeError(w http.ResponseWriter, proto string, status int, kind string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, errorBody(proto, status, kind))
}

func errorBody(proto string, status int, kind string) string {
	var typ, code, msg string
	switch kind {
	case "rate":
		typ, code, msg = "rate_limit_error", "rate_limit_exceeded", "fake upstream: too many requests"
	case "auth":
		typ, code, msg = "authentication_error", "invalid_api_key", "fake upstream: this key is not valid"
	default:
		typ, code, msg = "api_error", "server_error", fmt.Sprintf("fake upstream: status %d", status)
		if status == 529 {
			typ = "overloaded_error"
		}
	}
	if proto == "messages" {
		b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": typ, "message": msg}})
		return string(b)
	}
	if kind == "auth" {
		typ = "invalid_request_error"
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"type": typ, "code": code, "message": msg}})
	return string(b)
}
