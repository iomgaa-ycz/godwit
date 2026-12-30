package budgets

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	rememberedModels = 1024

	verdictCovers = 1
	verdictMisses = 2
)

type scope struct{ project, user, key string }

type owner struct{ project, key, parent, user string }

func (o owner) scopes() []scope {
	out := append(make([]scope, 0, 6), scope{})
	if o.project != "" {
		out = append(out, scope{project: o.project})
	}
	if o.user != "" {
		out = append(out, scope{user: o.user})
		if o.project != "" {
			out = append(out, scope{project: o.project, user: o.user})
		}
	}
	if o.key != "" {
		out = append(out, scope{key: o.key})
	}
	if o.parent != "" && o.parent != o.key {
		out = append(out, scope{key: o.parent})
	}
	return out
}

type matcher struct {
	budgetsapi.Pattern
	slot int
}

type rule struct {
	budgetsapi.Rule
	matcher  *matcher
	location *time.Location
	reset    time.Time

	target     string
	definition string
	place      int
	counter    *counter
}

func (r *rule) scope() scope { return scope{project: r.Project, user: r.UserID, key: r.KeyID} }

func (r *rule) rank() int {
	switch {
	case r.KeyID != "":
		return 4
	case r.UserID != "" && r.Project != "":
		return 3
	case r.UserID != "":
		return 2
	case r.Project != "":
		return 1
	}
	return 0
}

func (r *rule) cycleAt(at time.Time) (start, end time.Time) {
	return cycleAt(r.Cycle, r.CycleHours, r.location, at)
}

func (r *rule) begin(at time.Time) tally {
	if r.Cycle == budgetsapi.CycleTotal {
		return tally{start: r.CreatedAt}
	}
	start, end := r.cycleAt(at)
	return tally{start: start, end: end}
}

func (r *rule) digest(reset, start time.Time) string {
	text := r.definition + strconv.Quote(instant(reset))
	if r.Cycle == budgetsapi.CycleTotal {
		text += strconv.Quote(instant(start))
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func quoted(parts ...string) string { return fmt.Sprintf("%q", parts) }

type ruleSet struct {
	owner    *instance
	stored   *budgetsapi.StoredRules
	currency string
	dynamic  bool

	rules    []*rule
	scopes   map[scope][]*rule
	matchers map[string]*matcher

	mu       sync.RWMutex
	verdicts map[string][]atomic.Int32
}

func newRuleSet(p *instance, stored *budgetsapi.StoredRules, currency string, before *ruleSet) *ruleSet {
	s := &ruleSet{
		owner: p, stored: stored, currency: currency,
		matchers: map[string]*matcher{}, verdicts: map[string][]atomic.Int32{},
	}
	if stored == nil {
		stored = &budgetsapi.StoredRules{}
	}
	written := slices.Concat(p.config.rules, stored.Rules)
	for _, w := range written {
		if w.Origin == budgetsapi.OriginConfig && w.Metric == budgetsapi.MetricListCost {
			w.CapCurrency, s.dynamic = currency, true
		}
		r := &rule{Rule: w, location: p.config.location, reset: stored.Resets[w.ID]}
		if err := s.compile(r, before); err != nil {
			slog.Error(ID+": a stored budget cannot be read and does not count", "budget", w.ID, "err", err)
			continue
		}
		r.describe(p.config.zone)
		s.rules = append(s.rules, r)
	}
	slices.SortStableFunc(s.rules, func(a, b *rule) int {
		return cmp.Or(strings.Compare(a.Origin, b.Origin), cmp.Compare(a.rank(), b.rank()), strings.Compare(a.ID, b.ID))
	})
	for i, r := range s.rules {
		r.place = i
	}
	s.scopes = byScope(s.rules)
	return s
}

func (s *ruleSet) compile(r *rule, before *ruleSet) error {
	text := r.ModelPattern
	if text == "" {
		return nil
	}
	if s.matchers[text] == nil {
		next := &matcher{slot: len(s.matchers)}
		if before != nil && before.matchers[text] != nil {
			next.Pattern = before.matchers[text].Pattern
		} else {
			var err error
			if next.Pattern, err = budgetsapi.ParsePattern(text); err != nil {
				return fmt.Errorf("read the model pattern: %w", err)
			}
		}
		s.matchers[text] = next
	}
	r.matcher = s.matchers[text]
	return nil
}

func (r *rule) describe(zone string) {
	created := ""
	switch r.Cycle {
	case budgetsapi.CycleHours:
		zone = ""
	case budgetsapi.CycleTotal:
		zone, created = "", instant(r.CreatedAt)
	}
	r.target = quoted(r.Project, r.UserID, r.KeyID, r.ModelPattern, r.Metric, r.CapCurrency)
	r.definition = r.target + quoted(r.Cycle, strconv.Itoa(r.CycleHours), zone, created)
}

func byScope(rules []*rule) map[scope][]*rule {
	out := map[scope][]*rule{}
	for _, r := range rules {
		out[r.scope()] = append(out[r.scope()], r)
	}
	return out
}

func (s *ruleSet) match(among map[scope][]*rule, who owner, model string, direct bool) []*rule {
	var out []*rule
	var known []atomic.Int32
	name := modelkey.Normalize(model)
	for _, at := range who.scopes() {
		for _, r := range among[at] {
			if direct && r.Metric == budgetsapi.MetricListCost {
				continue
			}
			if r.matcher != nil {
				if known == nil {
					known = s.verdictsOf(name)
				}
				if !r.matcher.covers(name, known) {
					continue
				}
			}
			out = append(out, r)
		}
	}
	return out
}

func (s *ruleSet) verdictsOf(name string) []atomic.Int32 {
	s.mu.RLock()
	known := s.verdicts[name]
	s.mu.RUnlock()
	if known != nil {
		return known
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if known = s.verdicts[name]; known == nil {
		if len(s.verdicts) >= rememberedModels {
			clear(s.verdicts)
		}
		known = make([]atomic.Int32, len(s.matchers))
		s.verdicts[name] = known
	}
	return known
}

func (m *matcher) covers(name string, known []atomic.Int32) bool {
	switch known[m.slot].Load() {
	case verdictCovers:
		return true
	case verdictMisses:
		return false
	}
	if m.Match(name) {
		known[m.slot].Store(verdictCovers)
		return true
	}
	known[m.slot].Store(verdictMisses)
	return false
}

func (p *instance) ownerOf(call *contract.Call) owner {
	who := owner{project: call.Caller.Tags[contract.TagProject], key: call.Caller.KeyID}
	if who.key == "" {
		return who
	}
	if parent, user, ok := p.host.KeyLineage(who.key); ok {
		who.parent, who.user = parent, user
	}
	return who
}
