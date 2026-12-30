package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	metaFile      = "meta.json"
	costPrefix    = "cost-"
	costSuffix    = ".jsonl"
	dayLayout     = "2006-01-02"
	costQueue     = 4096
	syncLines     = 256
	syncEvery     = time.Second
	retainEvery   = time.Hour
	costLineType  = "cost"
	privateAccess = 0o600
)

type costLine struct {
	Version        int                `json:"version"`
	Type           string             `json:"type"`
	ProcessStart   time.Time          `json:"process_start"`
	CallID         string             `json:"call_id"`
	Seq            int                `json:"seq"`
	At             time.Time          `json:"at"`
	Project        string             `json:"project"`
	KeyID          string             `json:"key_id"`
	DirectKey      bool               `json:"direct_key"`
	Model          string             `json:"model"`
	UpstreamModel  string             `json:"upstream_model"`
	Account        string             `json:"account"`
	Adapter        string             `json:"adapter"`
	Usage          map[string]float64 `json:"usage"`
	Estimated      bool               `json:"estimated"`
	CostMicros     *int64             `json:"cost_micros"`
	ListCostMicros *int64             `json:"list_cost_micros"`
	PriceSource    *string            `json:"price_source"`
	PriceVersion   string             `json:"price_version"`
}

type costRecord struct {
	line  costLine
	table *tableSnapshot
}

type logSettings struct {
	sequence  uint64
	retention int
}

type metaData struct {
	Version  int    `json:"version"`
	Currency string `json:"currency"`
}

type costLog struct {
	env      *environment
	dir      string
	root     *os.Root
	queue    chan costRecord
	settings chan logSettings
	stopping chan struct{}
	done     chan struct{}
	started  bool
	failures alarm
	drops    alarm

	meta     *metaData
	applied  logSettings
	day      string
	file     *os.File
	torn     bool
	unsynced int
	written  map[string]map[string]bool
}

func newCostLog(env *environment, dir string, root *os.Root) *costLog {
	l := &costLog{
		env: env, dir: dir, root: root, queue: make(chan costRecord, costQueue), settings: make(chan logSettings, 1),
		stopping: make(chan struct{}), done: make(chan struct{}), written: map[string]map[string]bool{},
	}
	l.failures.message = "writing the cost log failed; calls are not affected"
	l.drops.message = "the cost log queue is full; lines are dropped"
	return l
}

func (l *costLog) start(meta *metaData) {
	if l.started {
		return
	}
	l.started, l.meta = true, meta
	go l.run()
}

func (l *costLog) configure(s logSettings) {
	select {
	case old := <-l.settings:
		if old.sequence > s.sequence {
			s = old
		}
	default:
	}
	l.settings <- s
}

func (l *costLog) stop() {
	if !l.started {
		return
	}
	close(l.stopping)
	<-l.done
}

func (l *costLog) enqueue(r costRecord) {
	select {
	case l.queue <- r:
	default:
		l.drops.raise(l.env.now())
	}
}

func (l *costLog) state() pricingapi.CostLog {
	out := pricingapi.CostLog{Storage: pricingapi.CostLogFile}
	out.WriteErrors, out.ErrorAt = l.failures.read()
	out.Dropped, _ = l.drops.read()
	return out
}

func (l *costLog) run() {
	defer close(l.done)
	l.attempt(l.writeMeta)
	var flush <-chan time.Time
	retain := l.env.after(retainEvery)
	for {
		select {
		case r := <-l.queue:
			l.attempt(func() error { return l.write(r) })
			if flush == nil {
				flush = l.env.after(syncEvery)
			}
		case <-flush:
			flush = nil
			l.attempt(l.sync)
		case s := <-l.settings:
			if s.sequence > l.applied.sequence {
				l.applied = s
				l.attempt(l.retain)
			}
		case <-retain:
			retain = l.env.after(retainEvery)
			l.attempt(l.retain)
		case <-l.stopping:
			for len(l.queue) > 0 {
				r := <-l.queue
				l.attempt(func() error { return l.write(r) })
			}
			l.attempt(l.closeFile)
			return
		}
	}
}

func (l *costLog) attempt(step func() error) {
	defer func() {
		if r := recover(); r != nil {
			l.failures.raise(l.env.now(), "err", fmt.Sprintf("panic: %v", r))
		}
	}()
	if err := step(); err != nil {
		l.failures.raise(l.env.now(), "err", err)
	}
}

func (l *costLog) writeMeta() error {
	if l.meta == nil {
		return nil
	}
	data, err := json.Marshal(l.meta)
	if err != nil {
		return fmt.Errorf("encode %s: %w", metaFile, err)
	}
	if err := filekit.WriteFile(filepath.Join(l.dir, metaFile), append(data, '\n'), privateAccess); err != nil {
		return fmt.Errorf("record the currency of the directory: %w", err)
	}
	l.meta = nil
	return nil
}

func (l *costLog) write(r costRecord) error {
	if err := l.writeMeta(); err != nil {
		return err
	}
	if err := l.open(r.line.At.Local().Format(dayLayout)); err != nil {
		return err
	}
	if !l.written[l.day][r.table.version] {
		data, err := r.table.pricesLine()
		if err != nil {
			return err
		}
		if err := l.append(data); err != nil {
			return fmt.Errorf("the price table: %w", err)
		}
		if l.written[l.day] == nil {
			l.written[l.day] = map[string]bool{}
		}
		l.written[l.day][r.table.version] = true
	}
	data, err := json.Marshal(r.line)
	if err != nil {
		return fmt.Errorf("encode a line: %w", err)
	}
	return l.append(data)
}

func (l *costLog) open(day string) error {
	if l.file != nil && l.day == day {
		return nil
	}
	err := l.closeFile()
	file, openErr := l.root.OpenFile(costPrefix+day+costSuffix, os.O_CREATE|os.O_APPEND|os.O_RDWR, privateAccess)
	if openErr != nil {
		return errors.Join(err, fmt.Errorf("open: %w", openErr))
	}
	size, torn, tailErr := tail(file)
	if tailErr != nil {
		return errors.Join(err, tailErr, file.Close())
	}
	if size == 0 {
		delete(l.written, day)
	}
	l.file, l.torn, l.day = file, torn, day
	if err != nil {
		l.failures.raise(l.env.now(), "err", err)
	}
	return nil
}

func tail(file *os.File) (size int64, torn bool, err error) {
	info, err := file.Stat()
	if err != nil {
		return 0, false, fmt.Errorf("stat: %w", err)
	}
	if info.Size() == 0 {
		return 0, false, nil
	}
	var last [1]byte
	if _, err := file.ReadAt(last[:], info.Size()-1); err != nil {
		return 0, false, fmt.Errorf("read the last byte: %w", err)
	}
	return info.Size(), last[0] != '\n', nil
}

func (l *costLog) append(data []byte) error {
	line := make([]byte, 0, len(data)+2)
	if l.torn {
		line = append(line, '\n')
	}
	line = append(append(line, data...), '\n')
	if _, err := l.file.Write(line); err != nil {
		return errors.Join(fmt.Errorf("append: %w", err), l.closeFile())
	}
	l.torn = false
	if l.unsynced++; l.unsynced >= syncLines {
		return l.sync()
	}
	return nil
}

func (l *costLog) sync() error {
	if l.file == nil || l.unsynced == 0 {
		return nil
	}
	l.unsynced = 0
	if err := l.file.Sync(); err != nil {
		delete(l.written, l.day)
		file := l.file
		l.file = nil
		return errors.Join(fmt.Errorf("sync: %w", err), file.Close())
	}
	return nil
}

func (l *costLog) closeFile() error {
	err := l.sync()
	if l.file == nil {
		return err
	}
	file := l.file
	l.file = nil
	if closeErr := file.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close: %w", closeErr))
	}
	return err
}

func (l *costLog) retain() error {
	if l.applied.retention == 0 {
		return nil
	}
	now := l.env.now().Local()
	today, oldest := now.Format(dayLayout), startOfDay(now).AddDate(0, 0, 1-l.applied.retention)
	var errs []error
	if l.day != today {
		errs = append(errs, l.closeFile())
	}
	files, err := fs.ReadDir(l.root.FS(), ".")
	if err != nil {
		errs = append(errs, fmt.Errorf("list the directory: %w", err))
	}
	for _, f := range files {
		name, dated := strings.CutPrefix(f.Name(), costPrefix)
		name, lined := strings.CutSuffix(name, costSuffix)
		day, err := time.ParseInLocation(dayLayout, name, time.Local)
		if !dated || !lined || err != nil || !day.Before(oldest) {
			continue
		}
		delete(l.written, name)
		if err := l.root.Remove(f.Name()); err != nil {
			errs = append(errs, fmt.Errorf("remove an expired day: %w", err))
		}
	}
	return errors.Join(errs...)
}

func startOfDay(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
}
