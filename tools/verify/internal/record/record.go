package record

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type Upstream struct {
	Seq           int64  `json:"seq"`
	RequestID     string `json:"request_id"`
	Marker        string `json:"marker"`
	Account       string `json:"account"`
	Protocol      string `json:"protocol"`
	Model         string `json:"model"`
	Stream        bool   `json:"stream"`
	Chained       bool   `json:"chained"`
	Fault         string `json:"fault"`
	Status        int    `json:"status"`
	BodyErr       string `json:"body_error,omitempty"`
	ArriveNS      int64  `json:"arrive_ns"`
	FirstNS       int64  `json:"first_ns"`
	LastNS        int64  `json:"last_ns"`
	EndNS         int64  `json:"end_ns"`
	ContentBytes  int    `json:"content_bytes"`
	ContentFrames int    `json:"content_frames"`
	CutByUs       bool   `json:"cut_by_upstream"`
	CutByKill     bool   `json:"cut_by_kill,omitempty"`
	GoneEarly     bool   `json:"gateway_went_away"`
	Draw          *Draw  `json:"draw,omitempty"`
}

type Mode struct {
	Kind       string        `json:"kind,omitempty"`
	Status     int           `json:"status,omitempty"`
	RetryAfter int           `json:"retry_after,omitempty"`
	TTFT       time.Duration `json:"ttft,omitempty"`
	Gap        time.Duration `json:"gap,omitempty"`
	Chunks     int           `json:"chunks,omitempty"`
	P429       float64       `json:"p429,omitempty"`
	P5xx       float64       `json:"p5xx,omitempty"`
	PDrop      float64       `json:"pdrop,omitempty"`
}

type Draw struct {
	Ordinal uint64 `json:"ordinal"`
	Mode    Mode   `json:"mode"`
}

type Intent struct {
	Marker  string `json:"marker"`
	Job     string `json:"job"`
	Agent   int    `json:"agent"`
	Seq     int    `json:"seq"`
	Ingress string `json:"ingress"`
	Project string `json:"project"`
	Model   string `json:"model"`
	Session string `json:"session"`
	AtNS    int64  `json:"at_ns"`
}

type Client struct {
	Marker         string  `json:"marker"`
	Job            string  `json:"job"`
	Agent          int     `json:"agent"`
	Seq            int     `json:"seq"`
	Ingress        string  `json:"ingress"`
	Project        string  `json:"project"`
	ProjectEcho    string  `json:"project_echo"`
	Model          string  `json:"model"`
	Session        string  `json:"session"`
	Deadline       string  `json:"deadline,omitempty"`
	StartNS        int64   `json:"start_ns"`
	HeaderNS       int64   `json:"header_ns"`
	FirstByteNS    int64   `json:"first_byte_ns"`
	FirstContentNS int64   `json:"first_content_ns"`
	EndNS          int64   `json:"end_ns"`
	Status         int     `json:"status"`
	CallID         string  `json:"call_id"`
	Account        string  `json:"account"`
	Outcome        string  `json:"outcome"`
	Policy         string  `json:"policy"`
	Terminal       string  `json:"terminal"`
	ErrorCode      string  `json:"error_code,omitempty"`
	ErrorType      string  `json:"error_type,omitempty"`
	ErrorShape     bool    `json:"error_shape_ok,omitempty"`
	KeepaliveNS    []int64 `json:"keepalive_ns,omitempty"`
	MaxGapNS       int64   `json:"max_gap_ns"`
	ContentFrames  int     `json:"content_frames"`
	ContentBytes   int     `json:"content_bytes"`
	Malformed      int     `json:"malformed"`
	Bytes          int64   `json:"bytes"`
	ClientErr      string  `json:"client_error,omitempty"`
}

func (c Client) Keepalives() int { return len(c.KeepaliveNS) }

type Sample struct {
	TNS        int64 `json:"t_ns"`
	RSSKiB     int64 `json:"rss_kib"`
	HWMKiB     int64 `json:"hwm_kib"`
	UTimeTicks int64 `json:"utime_ticks"`
	STimeTicks int64 `json:"stime_ticks"`
	Threads    int   `json:"threads"`
	FDs        int   `json:"fds"`
}

type Event struct {
	TNS      int64    `json:"t_ns"`
	Kind     string   `json:"kind"`
	Account  string   `json:"account,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Requests []string `json:"requests,omitempty"`
}

type Outbound struct {
	TNS         int64  `json:"t_ns"`
	BeforeLoad  bool   `json:"before_load,omitempty"`
	Method      string `json:"method"`
	Destination string `json:"destination"`
	Disposition string `json:"disposition"`
}

type Clock struct {
	zero   atomic.Pointer[time.Time]
	loaded atomic.Bool
}

func NewClock(provisional time.Time) *Clock {
	c := &Clock{}
	c.zero.Store(&provisional)
	return c
}

func (c *Clock) Start(t time.Time) {
	c.zero.Store(&t)
	c.loaded.Store(true)
}

func (c *Clock) Zero() time.Time { return *c.zero.Load() }

func (c *Clock) Since() int64 { return int64(time.Since(*c.zero.Load())) }

func (c *Clock) Loaded() bool { return c.loaded.Load() }

var ErrClosed = errors.New("record written after its file was closed")

type Writer struct {
	mu     sync.Mutex
	f      *os.File
	buf    *bufio.Writer
	err    error
	closed bool
	late   int
}

func Create(root *os.Root, name string) (*Writer, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", name, err)
	}
	return NewWriter(f), nil
}

func NewWriter(f *os.File) *Writer {
	return &Writer{f: f, buf: bufio.NewWriterSize(f, 1<<16)}
}

func (w *Writer) Put(v any) {
	b, err := json.Marshal(v)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.closed:
		w.late++
	case w.err != nil:
	case err != nil:
		w.err = fmt.Errorf("encode record for %s: %w", w.f.Name(), err)
	default:
		if _, err := w.buf.Write(append(b, '\n')); err != nil {
			w.err = fmt.Errorf("write %s: %w", w.f.Name(), err)
		}
	}
}

func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	w.closed = true
	return errors.Join(w.err, w.buf.Flush(), w.f.Close())
}

func (w *Writer) Late() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.late
}

func Read[T any](root *os.Root, name string) ([]T, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	return decodeLines[T](f, name)
}

func decodeLines[T any](r io.Reader, name string) ([]T, error) {
	var out []T
	rd := bufio.NewReaderSize(r, 1<<20)
	for n := 1; ; n++ {
		line, err := rd.ReadBytes('\n')
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				return nil, fmt.Errorf("%s line %d is truncated: no line end", name, n)
			}
			var v T
			if err := json.Unmarshal(line, &v); err != nil {
				return nil, fmt.Errorf("decode %s line %d: %w", name, n, err)
			}
			out = append(out, v)
		}
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
	}
}

func ReadJSON[T any](root *os.Root, name string) (T, error) {
	var v T
	b, err := root.ReadFile(name)
	if err != nil {
		return v, fmt.Errorf("read %s: %w", name, err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("decode %s: %w", name, err)
	}
	return v, nil
}

func WriteJSON(root *os.Root, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	_, werr := f.Write(append(b, '\n'))
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}
