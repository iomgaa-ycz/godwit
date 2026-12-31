package budgets

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type place struct {
	dir   string
	costs pricingapi.Costs
}

type registry struct {
	mu       sync.Mutex
	sequence uint64
	domains  map[place]*domain
}

func newRegistry() *registry { return &registry{domains: map[place]*domain{}} }

type domain struct {
	env    *environment
	place  place
	refs   int
	opened time.Time
	root   *os.Root
	unlock func() error
	log    *countLog

	launch     sync.Once
	remembered string
	kick       chan struct{}
	rescan     chan struct{}
	stopping   chan struct{}
	scanned    chan struct{}
	written    chan struct{}

	building sync.Mutex
	set      atomic.Pointer[ruleSet]
	locked   atomic.Pointer[string]

	mu           sync.Mutex
	last         time.Time
	counters     map[string]*counter
	calls        map[string]*callState
	pending      []*countLine
	sizes        map[string]int64
	base         *snapshot
	writeErrors  uint64
	lastErrorAt  time.Time
	failingSince time.Time
	changes      uint64
	merges       uint64

	unpriced alarm
	capped   alarm
	dropped  alarm
	failures alarm
}

type counter struct {
	tally
	rule     *rule
	reserved int64
	waiting  *backfill
}

type hold struct {
	rule   *rule
	held   int64
	amount int64
	known  bool
}

type callState struct {
	holds    []hold
	recorded bool
	served   string
}

func (r *registry) join(p *instance) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := place{dir: p.config.dir}
	if at.dir == "" {
		at.costs = p.costs
	}
	d := r.domains[at]
	if d == nil {
		var err error
		if d, err = openDomain(p.env, at); err != nil {
			return err
		}
	}
	if err := d.probe(); err != nil {
		if d.refs == 0 {
			err = errors.Join(err, d.close())
		}
		return err
	}
	r.sequence++
	p.sequence, p.domain = r.sequence, d
	r.domains[at] = d
	d.refs++
	return nil
}

func (r *registry) leave(p *instance) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := p.domain
	if d.refs--; d.refs > 0 || d.root == nil {
		return
	}
	delete(r.domains, d.place)
	if err := d.close(); err != nil {
		slog.Warn(ID+": releasing the directory failed", "err", err)
	}
}

func openDomain(env *environment, at place) (*domain, error) {
	d := &domain{
		env: env, place: at, opened: env.now().Round(0).UTC(), unlock: func() error { return nil },
		kick: make(chan struct{}, 1), rescan: make(chan struct{}, 1),
		stopping: make(chan struct{}), scanned: make(chan struct{}), written: make(chan struct{}),
		counters: map[string]*counter{}, calls: map[string]*callState{}, sizes: map[string]int64{},
		unpriced: alarm{message: "an upstream model has no list price; cost budgets do not count it"},
		capped:   alarm{message: "standard tokens went over the largest amount and were cut to it"},
		dropped:  alarm{message: "the count log queue is full; lines are dropped"},
		failures: alarm{message: "writing the count log failed"},
	}
	if at.dir == "" {
		return d, nil
	}
	var err error
	if d.unlock, err = filekit.Lock(filepath.Join(at.dir, ID)); err != nil {
		return nil, fmt.Errorf("lock the directory: %w", err)
	}
	if d.root, err = os.OpenRoot(at.dir); err != nil {
		return nil, errors.Join(fmt.Errorf("open the directory: %w", err), d.unlock())
	}
	d.log = &countLog{domain: d}
	if err := errors.Join(d.readMeta(), d.listDays()); err != nil {
		return nil, errors.Join(err, d.close())
	}
	return d, nil
}

func (d *domain) listDays() error {
	files, err := fs.ReadDir(d.root.FS(), ".")
	if err != nil {
		return fmt.Errorf("list the directory: %w", err)
	}
	for _, f := range files {
		day, dated := strings.CutPrefix(f.Name(), countPrefix)
		day, lined := strings.CutSuffix(day, countSuffix)
		if _, err := time.Parse(time.DateOnly, day); !dated || !lined || err != nil {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return fmt.Errorf("read the size of %s: %w", f.Name(), err)
		}
		d.sizes[day] = info.Size()
	}
	return nil
}

func (d *domain) probe() error {
	if d.root == nil {
		return nil
	}
	file, err := os.CreateTemp(d.place.dir, "."+ID+"-probe-*")
	if err != nil {
		return fmt.Errorf("create a probe file: %w", err)
	}
	_, err = file.WriteString(ID)
	if err := errors.Join(err, file.Close(), os.Remove(file.Name())); err != nil {
		return fmt.Errorf("write and remove a probe file: %w", err)
	}
	return nil
}

func (d *domain) start(p *instance) {
	d.launch.Do(func() {
		if d.root == nil {
			return
		}
		base := d.readSnapshot()
		if base != nil {
			d.remembered = base.Currency
		}
		d.mu.Lock()
		d.base = base
		d.mu.Unlock()
		d.align(p, false)
		go d.backfill()
		go d.log.run()
	})
	d.align(p, false)
}

func (d *domain) close() error {
	launched := true
	d.launch.Do(func() { launched = false })
	close(d.stopping)
	if launched {
		<-d.written
	}
	return errors.Join(d.root.Close(), d.unlock())
}

func (d *domain) currency() string {
	if locked := d.locked.Load(); locked != nil {
		return *locked
	}
	return ""
}

func (d *domain) lockCurrency(currency string) {
	if currency != "" {
		d.locked.CompareAndSwap(nil, &currency)
	}
}

func (d *domain) capCurrency(p *instance, asked bool) string {
	if locked := d.currency(); locked != "" {
		return locked
	}
	if asked {
		return p.ledger()
	}
	if set := d.set.Load(); set != nil {
		return set.currency
	}
	return d.remembered
}

func (d *domain) align(p *instance, asked bool) *ruleSet {
	if set := d.set.Load(); d.upToDate(set, p, asked) {
		return set
	}
	d.building.Lock()
	defer d.building.Unlock()
	before := d.set.Load()
	if d.upToDate(before, p, asked) {
		return before
	}
	if before != nil && before.owner.sequence > p.sequence {
		p = before.owner
	}
	set := newRuleSet(p, p.host.StoredRules(), d.capCurrency(p, asked), before)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.adopt(set)
	d.set.Store(set)
	signal(d.rescan)
	return set
}

func (d *domain) upToDate(set *ruleSet, p *instance, asked bool) bool {
	return set != nil && set.owner.sequence >= p.sequence && set.stored == set.owner.host.StoredRules() &&
		(!set.dynamic || set.currency == d.capCurrency(set.owner, asked))
}

func (d *domain) adopt(set *ruleSet) {
	now := d.tick()
	next := make(map[string]*counter, len(set.rules))
	var upto map[string]int64
	await := func(c *counter, averages bool) {
		if d.root == nil {
			return
		}
		if upto == nil {
			upto = maps.Clone(d.sizes)
		}
		c.waiting = &backfill{upto: upto, rest: d.pending[:len(d.pending):len(d.pending)], averages: averages}
	}
	for _, r := range set.rules {
		c := d.counters[r.ID]
		switch {
		case c == nil || c.rule.target != r.target:
			c = &counter{tally: r.begin(now)}
			await(c, true)
		case c.rule.definition != r.definition:
			c.tally = r.begin(now)
			await(c, true)
		case !c.rule.reset.Equal(r.reset):
			averages := c.waiting != nil && c.waiting.averages
			c.clearCounts()
			if averages {
				c.current, c.previous = outputs{}, outputs{}
			}
			await(c, averages)
		}
		c.rule, r.counter = r, c
		next[r.ID] = c
	}
	d.counters = next
	d.changes++
}

func (d *domain) tick() time.Time {
	if now := d.env.now().Round(0).UTC(); now.After(d.last) {
		d.last = now
	}
	return d.last
}

func (d *domain) refresh(c *counter, set *ruleSet, now time.Time) {
	c.advance(c.rule, now)
	if c.start.IsZero() && c.waiting == nil {
		c.start = d.firstUse(set.owner)
	}
}

func (d *domain) firstUse(p *instance) time.Time {
	if start := p.host.ProcessStart(); !start.IsZero() {
		return start.UTC()
	}
	return d.opened
}

func (d *domain) anyWaiting() bool {
	for _, c := range d.counters {
		if c.waiting != nil {
			return true
		}
	}
	return false
}

func (d *domain) post(set *ruleSet, line *countLine, hits []*rule) (posted, dropped bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set.Load() != set {
		return false, false
	}
	line.At = d.tick()
	for _, r := range hits {
		d.refresh(r.counter, set, line.At)
		r.counter.add(r, line, true, true)
	}
	if line.Type == requestLine {
		d.release(line.CallID)
	} else {
		state := d.calls[line.CallID]
		if state == nil {
			state = &callState{}
			d.calls[line.CallID] = state
		}
		state.recorded, state.served = true, line.Model
	}
	d.changes++
	return true, !d.enqueue(line)
}

func (d *domain) release(callID string) {
	state := d.calls[callID]
	if state == nil {
		return
	}
	for _, h := range state.holds {
		h.rule.counter.reserved -= h.held
	}
	delete(d.calls, callID)
}

func (d *domain) enqueue(line *countLine) bool {
	switch {
	case d.root == nil:
		return true
	case len(d.pending) >= queueLines:
		d.writeErrors++
		d.lastErrorAt = line.At
		if d.failingSince.IsZero() {
			d.failingSince = line.At
		}
		return false
	}
	d.pending = append(d.pending, line)
	if len(d.pending) >= flushLines && d.failingSince.IsZero() {
		signal(d.kick)
	}
	return true
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
