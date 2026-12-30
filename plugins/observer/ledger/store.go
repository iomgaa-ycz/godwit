package ledger

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	dayLayout = "2006-01-02"
)

type envelope struct {
	Version int             `json:"version"`
	Record  contract.Record `json:"record"`
	Cost    *costLine       `json:"cost,omitempty"`
}

type dayFile struct {
	day, source, lastSource                        string
	rawSize, packedSize, unpackedSize, archiveBase int64
	sourceSize                                     int64
	sourcePacked                                   bool
	incarnation                                    uint64
	generation                                     int
	deletePending                                  bool
	bases                                          map[int]int64
}

func (d *dayFile) state() dayState {
	return dayState{generation: d.incarnation, first: d.archiveBase, bases: d.bases}
}

type dayState struct {
	generation uint64
	first      int64
	bases      map[int]int64
}

type indexedEvent struct {
	contract.Record
	day        string
	generation uint64
	segment    int
	offset     int64
}

const warnInterval = 10 * time.Minute

type warnNote struct {
	message   string
	operation string
	failures  uint64
	detail    string
}

func (n *warnNote) emit() {
	if n == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			func() {
				defer func() { _ = recover() }()
				slog.Error("ledger warning handler panicked", "panic", r)
			}()
		}
	}()
	args := []any{"operation", n.operation, "failures", n.failures}
	if n.detail != "" {
		args = append(args, "detail", n.detail)
	}
	slog.Warn(cmp.Or(n.message, "ledger operation failed"), args...)
}

type replayResult struct {
	day          string
	unpackedSize int64
	marker       packedSource
}

type store struct {
	dir                                              string
	refs                                             int
	nextConfig, appliedConfig                        uint64
	unlock                                           func() error
	costs                                            pricingapi.Costs
	costsLeftOut, costTotalsCapped                   costCounter
	ioMu                                             sync.Mutex
	closed                                           bool
	diskMu                                           sync.RWMutex
	days                                             map[string]*dayFile
	nextDay                                          uint64
	initial                                          []dayFile
	mu                                               sync.Mutex
	cfg                                              config
	maxLine                                          atomic.Int64
	pipe                                             *pipeline
	writeFailures, maintenanceFailures               uint64
	lastWriteWarn, lastMaintenanceWarn               time.Time
	lastPolicyWarn                                   time.Time
	pendingWriteFailures, pendingMaintenanceFailures uint64
	cacheVersion                                     uint64
	cache                                            map[string][]byte
	flights                                          map[string]*flight
	gate                                             chan struct{}
	scanAttempts                                     int
	cancel                                           context.CancelFunc
	done                                             chan struct{}
}

func openStore(c config, unlock func() error) (*store, error) {
	files, err := os.ReadDir(c.Dir)
	if err != nil {
		return nil, fmt.Errorf("ledger: list directory: %w", err)
	}
	s := &store{dir: c.Dir, cfg: c, unlock: unlock, costs: c.costs, days: map[string]*dayFile{}, cache: map[string][]byte{}, flights: map[string]*flight{}, gate: make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))}
	s.maxLine.Store(lineLimitBytes(c.MaxLineMiB))
	dates := map[string]dayState{}
	for _, f := range files {
		name := f.Name()
		day := strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".jsonl")
		staged := strings.HasPrefix(name, sourcePrefix) && len(name) > len(sourcePrefix)+len(dayLayout)+1
		if staged {
			day = name[len(sourcePrefix) : len(sourcePrefix)+len(dayLayout)]
		}
		if !staged && name != day+".jsonl" && name != day+".jsonl.gz" {
			continue
		}
		if _, err := time.Parse(dayLayout, day); err != nil {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return nil, fmt.Errorf("ledger: stat day file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("ledger: day file is not a regular file")
		}
		d := s.dayLocked(day)
		dates[day] = d.state()
		if staged {
			if d.source != "" {
				return nil, errors.New("ledger: multiple pending compression sources")
			}
			d.source, d.sourceSize = name, info.Size()
		} else if strings.HasSuffix(name, ".gz") {
			d.packedSize = info.Size()
		} else {
			d.rawSize = info.Size()
		}
	}
	for _, d := range s.days {
		s.initial = append(s.initial, *d)
	}
	slices.SortFunc(s.initial, func(a, b dayFile) int { return strings.Compare(a.day, b.day) })
	s.pipe = newPipeline(c, dates)
	s.cacheVersion = s.pipe.published.Load().version
	return s, nil
}

func (s *store) dayLocked(day string) *dayFile {
	d := s.days[day]
	if d == nil {
		s.nextDay++
		d = &dayFile{day: day, incarnation: s.nextDay, bases: map[int]int64{0: 0}}
		s.days[day] = d
	}
	return d
}

func validRecord(r contract.Record) bool {
	switch r.Kind {
	case contract.RecordCallEnd:
		return r.Call != nil
	case contract.RecordAccountChange:
		return r.AccountChange != nil
	case contract.RecordProcess:
		return r.Process != nil
	}
	return false
}

func (s *store) ObserveRecord(ctx context.Context, r contract.Record) {
	if !validRecord(r) {
		return
	}
	data, cost, ok := s.encodeLine(r)
	if !ok {
		s.failure(false)
		return
	}
	tok, err := s.reserveEntry(ctx, int64(len(data)))
	if err != nil {
		s.failure(false)
		return
	}
	defer s.releaseToken(tok)
	entry := deriveDetached(r, cost)
	if !s.appendRecord(ctx, r.At.Local().Format(dayLayout), data, tok, entry) {
		s.failure(false)
	}
}

func (s *store) encodeLine(r contract.Record) ([]byte, *pricingapi.CallCost, bool) {
	limit := s.maxLine.Load()
	cost := s.sealedCost(r)
	line := envelope{Version: 1, Record: r, Cost: newCostLine(cost)}
	data, err := json.Marshal(line)
	if err != nil {
		return nil, nil, false
	}
	if cost != nil && int64(len(data)) >= limit {
		line.Cost, cost = nil, nil
		if data, err = json.Marshal(line); err != nil {
			return nil, nil, false
		}
		if int64(len(data)) < limit {
			s.countCost(&s.costsLeftOut, "ledger: call kept without its cost, which would pass max_line_mib")
		}
	}
	return append(data, '\n'), cost, int64(len(data)) < limit
}

func (s *store) appendRecord(ctx context.Context, day string, data []byte, tok *token, entry *item) bool {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if s.closed || ctx.Err() != nil {
		return false
	}
	d := s.dayLocked(day)
	path := filepath.Join(s.dir, day+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600) //nolint:gosec
	if err != nil {
		return false
	}
	off := d.rawSize
	if off > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], off-1); err != nil {
			_ = f.Close()
			return false
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
			off++
		}
	}
	n, werr := f.Write(data)
	cerr := f.Close()
	d.rawSize += int64(n)
	if werr != nil || n != len(data) || cerr != nil {
		return false
	}
	loc := ledgerapi.Summary{Day: day, Offset: off, Segment: d.generation, DayGeneration: d.incarnation}
	entry.place(loc, d.state())
	return s.submit(tok, entry)
}

func (s *store) countFailureLocked(maintenance bool) *warnNote {
	now := time.Now()
	total, pending, last := &s.writeFailures, &s.pendingWriteFailures, &s.lastWriteWarn
	operation := "write"
	if maintenance {
		total, pending, last = &s.maintenanceFailures, &s.pendingMaintenanceFailures, &s.lastMaintenanceWarn
		operation = "maintenance"
	}
	*total++
	*pending++
	if last.IsZero() || now.Sub(*last) >= warnInterval {
		note := &warnNote{operation: operation, failures: *pending}
		*pending = 0
		*last = now
		return note
	}
	return nil
}

func (s *store) countFailure(maintenance bool) *warnNote {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.countFailureLocked(maintenance)
}

func (s *store) failure(maintenance bool) {
	s.countFailure(maintenance).emit()
}

func (s *store) start(parent context.Context) {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	if s.closed {
		return
	}
	if s.done != nil {
		select {
		case <-s.done:
		default:
			return
		}
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	s.cancel = cancel
	done := make(chan struct{})
	s.done = done
	go func() {
		defer close(done)
		defer func() {
			if recover() != nil {
				s.failure(true)
			}
		}()
		if err := s.scanWithRetry(ctx); err != nil {
			return
		}
		s.cycle(ctx, time.Now())
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.cycle(ctx, now)
			}
		}
	}()
}

func (s *store) cycle(ctx context.Context, now time.Time) {
	snap, err := s.view(ctx)
	if err != nil {
		return
	}
	if !snap.status.Ready {
		if err := s.recoverIndex(ctx); err != nil && ctx.Err() != nil {
			return
		}
	}
	s.maintain(ctx, now)
}

func (s *store) recoverIndex(ctx context.Context) error {
	return s.scanWithRetry(ctx)
}

func (s *store) markClosed() {
	s.ioMu.Lock()
	s.closed = true
	s.ioMu.Unlock()
}

func (s *store) stopMaintenance() {
	s.ioMu.Lock()
	cancel, done := s.cancel, s.done
	s.ioMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *store) stop() {
	s.markClosed()
	s.stopMaintenance()
	s.seal()
	s.drain()
}

func lines(ctx context.Context, r io.Reader, offset, limit int64, visit func([]byte, int64)) (int64, error) {
	rd := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	var size int64
	oversized := false
	for {
		if err := ctx.Err(); err != nil {
			return offset, fmt.Errorf("ledger: scan cancelled: %w", err)
		}
		b, err := rd.ReadSlice('\n')
		if cerr := ctx.Err(); cerr != nil {
			return offset, fmt.Errorf("ledger: scan cancelled: %w", cerr)
		}
		size += int64(len(b))
		if !oversized {
			if size > limit {
				line, oversized = nil, true
			} else {
				line = append(line, b...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return offset, fmt.Errorf("ledger: read line: %w", err)
		}
		if size > 0 {
			visit(line, offset)
			offset += size
		}
		if errors.Is(err, io.EOF) {
			return offset, nil
		}
		line, size, oversized = line[:0], 0, false
	}
}

func (s *store) scanWithRetry(ctx context.Context) error {
	for attempt := 0; ; attempt++ {
		err := s.scan(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		if !errors.Is(err, errEventDefectCounted) {
			s.failure(true)
		}
		if attempt == 2 {
			return err
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("ledger: scan retry cancelled: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func (s *store) scan(ctx context.Context) error {
	initials, err := s.scanBoundary(ctx)
	if err != nil {
		return err
	}
	history, results, err := s.replay(ctx, initials)
	if err != nil {
		return err
	}
	s.commitLayout(results)
	if err := s.install(ctx, history); err != nil {
		return err
	}
	debug.FreeOSMemory()
	return nil
}

func (s *store) replay(ctx context.Context, initials []dayFile) (*indexState, []replayResult, error) {
	s.mu.Lock()
	cfg := s.cfg
	limit := s.maxLine.Load()
	s.mu.Unlock()
	dates := make(map[string]dayState, len(initials))
	for _, initial := range initials {
		dates[initial.day] = dayState{generation: initial.incarnation}
	}
	history := newIndexState(cfg, dates)
	defer func() { history.warning().emit() }()
	run := s.newReplayRun(ctx, initials, limit)
	results, err := consumeReplay(history, run)
	if p, ok := errors.AsType[replayPanic](err); ok {
		panic(p.value)
	}
	if err != nil {
		return nil, nil, err
	}
	return history, results, nil
}

func (s *store) commitLayout(results []replayResult) {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	for _, result := range results {
		d := s.days[result.day]
		if d == nil {
			continue
		}
		d.unpackedSize = result.unpackedSize
		if result.marker.Source != "" {
			d.lastSource = result.marker.Source
		}
		d.sourcePacked = d.source != "" && result.marker.Source == d.source
		d.bases = maps.Clone(d.bases)
		d.bases[d.generation] = result.unpackedSize + d.pendingSize()
	}
}

func (s *store) submitInstall(ctx context.Context, history *indexState) (<-chan error, error) {
	tok, err := s.reserveCommand(ctx)
	if err != nil {
		return nil, err
	}
	defer s.releaseToken(tok)
	reply := make(chan error, 1)
	s.ioMu.Lock()
	dates := make(map[string]dayState, len(s.days))
	for day, d := range s.days {
		dates[day] = d.state()
	}
	accepted := s.submit(tok, &item{kind: itemInstall, history: history, dates: dates, reply: reply})
	s.ioMu.Unlock()
	if !accepted {
		return nil, errPipelineClosed
	}
	return reply, nil
}

func (s *store) install(ctx context.Context, history *indexState) error {
	reply, err := s.submitInstall(ctx, history)
	if err != nil {
		return err
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return fmt.Errorf("ledger: install wait: %w", ctx.Err())
	}
}

func (s *store) scanSource(ctx context.Context, name string, size, offset, limit int64, visit func([]byte, int64)) error {
	f, err := os.Open(filepath.Join(s.dir, name)) //nolint:gosec
	if err != nil {
		return fmt.Errorf("ledger: open scan input: %w", err)
	}
	_, err = lines(ctx, io.LimitReader(f, size), offset, limit, visit)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("ledger: scan day: %w", err)
	}
	return nil
}

func (s *store) scanBoundary(ctx context.Context) ([]dayFile, error) {
	tok, err := s.reserveCommand(ctx)
	if err != nil {
		return nil, err
	}
	defer s.releaseToken(tok)
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	s.scanAttempts++
	if s.scanAttempts == 1 {
		return slices.Clone(s.initial), nil
	}
	var initial []dayFile
	for _, current := range s.days {
		d := *current
		for _, ext := range []string{".jsonl", ".jsonl.gz"} {
			info, err := os.Stat(filepath.Join(s.dir, d.day+ext))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("ledger: refresh scan boundary: %w", err)
			}
			var size int64
			if err == nil {
				size = info.Size()
			}
			if ext == ".jsonl" {
				d.rawSize = size
			} else {
				d.packedSize = size
			}
		}
		current.rawSize, current.packedSize = d.rawSize, d.packedSize
		initial = append(initial, d)
	}
	slices.SortFunc(initial, func(a, b dayFile) int { return strings.Compare(a.day, b.day) })
	if !s.submit(tok, &item{kind: itemReset}) {
		return nil, errPipelineClosed
	}
	return initial, nil
}
