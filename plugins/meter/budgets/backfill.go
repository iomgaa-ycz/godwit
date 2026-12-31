package budgets

import (
	"bufio"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
)

const (
	longestLine   = 1 << 20
	linesPerCheck = 1024
	retryAfter    = 5 * time.Second
)

var errStopping = errors.New("the gateway is stopping")

type backfill struct {
	upto     map[string]int64
	rest     []*countLine
	averages bool

	planned    bool
	start, end time.Time
	counted    map[string]int64
	averaged   map[string]int64
}

type job struct {
	*backfill
	rule    *rule
	counter *counter
	tally   tally
	since   string
	edges   struct{ counted, averaged, upto int64 }
}

type lineKey struct{ a, b uint64 }

type scan struct {
	domain  *domain
	set     *ruleSet
	jobs    []*job
	places  []*job
	among   map[scope][]*rule
	seeds   [2]maphash.Seed
	in      *bufio.Reader
	first   time.Time
	latest  time.Time
	lines   int
	damaged int
}

func (d *domain) backfill() {
	defer close(d.scanned)
	var retry <-chan time.Time
	for {
		select {
		case <-d.rescan:
		case <-retry:
		case <-d.stopping:
			return
		}
		retry = nil
		var err error
		for more := true; more && err == nil; {
			err = protect(func() (err error) {
				more, err = d.scan()
				return err
			})
		}
		if err != nil && !errors.Is(err, errStopping) {
			slog.Warn(ID+": reading the count log failed; it is tried again", "err", err)
			retry = d.env.after(retryAfter)
		}
	}
}

func (d *domain) scan() (more bool, err error) {
	s := d.plan()
	if len(s.jobs) == 0 {
		return false, nil
	}
	began := time.Now()
	s.in = bufio.NewReaderSize(nil, longestLine)
	for _, day := range s.days() {
		if err := s.readDay(day); err != nil {
			return false, fmt.Errorf("%s: %w", day, err)
		}
	}
	for _, j := range s.jobs {
		alone := map[scope][]*rule{j.rule.scope(): {j.rule}}
		for _, line := range j.rest {
			s.see(line)
			if len(s.set.match(alone, line.owner(), line.Model, line.DirectKey)) > 0 {
				j.tally.add(j.rule, line, true, j.averages)
			}
		}
	}
	d.merge(s)
	slog.Info(ID+": budgets were counted from the count log", "budgets", len(s.jobs), "lines", s.lines, "damaged", s.damaged, "duration", time.Since(began))
	return true, nil
}

func (d *domain) plan() *scan {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &scan{domain: d, set: d.set.Load(), seeds: [2]maphash.Seed{maphash.MakeSeed(), maphash.MakeSeed()}}
	s.places = make([]*job, len(s.set.rules))
	saved := map[string]savedTally{}
	if d.base != nil {
		d.last = later(d.last, d.base.At.UTC())
		for _, b := range d.base.Budgets {
			saved[b.ID] = b
		}
	}
	var rules []*rule
	for _, r := range s.set.rules {
		w := r.counter.waiting
		if w == nil {
			continue
		}
		if !w.planned {
			w.planned, w.start, w.end = true, r.counter.start, r.counter.end
			if b, ok := saved[r.ID]; ok {
				d.resume(r, w, b)
			}
		}
		j := &job{backfill: w, rule: r, counter: r.counter, tally: tally{start: w.start, end: w.end}}
		since := w.start
		if !w.averages {
			since = later(since, r.reset)
		}
		if !since.IsZero() {
			j.since = since.UTC().Format(time.DateOnly)
		}
		s.places[r.place], s.jobs = j, append(s.jobs, j)
		rules = append(rules, r)
	}
	d.base = nil
	s.among = byScope(rules)
	return s
}

func (d *domain) resume(r *rule, w *backfill, b savedTally) {
	t := b.tally()
	if b.Digest != r.digest(b.ResetAt, t.start) || !r.fits(t) {
		return
	}
	w.start, w.end, w.averaged = t.start, t.end, d.base.Files
	if b.ResetAt.Equal(r.reset) {
		w.counted = d.base.Files
	} else {
		t.clearCounts()
	}
	now := d.tick()
	r.counter.advance(r, now)
	t.advance(r, now)
	r.counter.absorb(t)
}

func (r *rule) fits(t tally) bool {
	if r.Cycle == budgetsapi.CycleTotal {
		return !t.start.IsZero()
	}
	start, end := r.cycleAt(t.start)
	return start.Equal(t.start) && end.Equal(t.end)
}

func (s *scan) days() []string {
	days := map[string]bool{}
	for _, j := range s.jobs {
		for day := range j.upto {
			days[day] = days[day] || day >= j.since
		}
	}
	maps.DeleteFunc(days, func(_ string, needed bool) bool { return !needed })
	return slices.Sorted(maps.Keys(days))
}

func (s *scan) readDay(day string) error {
	from, upto := int64(-1), int64(0)
	for _, j := range s.jobs {
		j.edges.counted, j.edges.averaged, j.edges.upto = j.counted[day], j.averaged[day], j.upto[day]
		if day < j.since {
			continue
		}
		begins := j.edges.counted
		if j.averages {
			begins = min(begins, j.edges.averaged)
		}
		if from < 0 || begins < from {
			from = begins
		}
		upto = max(upto, j.edges.upto)
	}
	if from >= upto {
		return nil
	}
	file, err := s.domain.root.Open(countPrefix + day + countSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	return errors.Join(s.readLines(from, io.NewSectionReader(file, from, upto-from)), file.Close())
}

func (s *scan) readLines(at int64, from io.Reader) error {
	s.in.Reset(from)
	seen := map[lineKey]struct{}{}
	for cut := false; ; {
		if s.lines%linesPerCheck == 0 {
			select {
			case <-s.domain.stopping:
				return errStopping
			default:
			}
		}
		raw, err := s.in.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !long && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read: %w", err)
		}
		if !cut && !long && len(raw) > 1 {
			s.lines++
			s.take(raw, at, seen)
		}
		at += int64(len(raw))
		if cut = long; err != nil && !long {
			return nil
		}
	}
}

func (s *scan) take(raw []byte, at int64, seen map[lineKey]struct{}) {
	var line countLine
	if err := jsonv2.Unmarshal(raw, &line); err != nil || line.Version != storedVersion || line.CallID == "" ||
		(line.Type != requestLine && (line.Type != attemptLine || line.Usage == nil)) {
		s.damaged++
		return
	}
	id := struct {
		start int64
		call  string
		kind  string
		seq   int
	}{line.ProcessStart.UnixNano(), line.CallID, line.Type, line.Seq}
	key := lineKey{maphash.Comparable(s.seeds[0], id), maphash.Comparable(s.seeds[1], id)}
	if _, twice := seen[key]; twice {
		return
	}
	seen[key] = struct{}{}
	s.see(&line)
	for _, r := range s.set.match(s.among, line.owner(), line.Model, line.DirectKey) {
		if j := s.places[r.place]; at < j.edges.upto {
			j.tally.add(r, &line, at >= j.edges.counted, j.averages && at >= j.edges.averaged)
		}
	}
}

func (s *scan) see(line *countLine) {
	if s.first.IsZero() || line.At.Before(s.first) {
		s.first = line.At
	}
	s.latest = later(s.latest, line.At)
}

func (d *domain) merge(s *scan) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = later(d.last, s.latest.UTC())
	now := d.tick()
	for _, j := range s.jobs {
		c := j.counter
		if c.waiting != j.backfill {
			continue
		}
		if j.tally.start.IsZero() {
			j.tally.start = s.first.UTC()
		}
		c.advance(c.rule, now)
		j.tally.advance(c.rule, now)
		c.absorb(j.tally)
		c.waiting = nil
	}
	d.changes++
	d.merges++
}
