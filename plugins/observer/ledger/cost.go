package ledger

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type costLine struct {
	Currency     string            `json:"currency"`
	PriceVersion string            `json:"price_version"`
	Attempts     []costLineAttempt `json:"attempts,omitempty"`
	Omitted      []costLineOmitted `json:"omitted,omitempty"`
}

type costLineAttempt struct {
	Seq            int     `json:"seq"`
	CostMicros     *int64  `json:"cost_micros"`
	ListCostMicros *int64  `json:"list_cost_micros"`
	PriceSource    *string `json:"price_source"`
}

type costLineOmitted struct {
	Account        string `json:"account"`
	Adapter        string `json:"adapter"`
	Attempts       int    `json:"attempts"`
	CostMicros     int64  `json:"cost_micros"`
	ListCostMicros int64  `json:"list_cost_micros"`
	Unpriced       int    `json:"unpriced"`
	ListUnpriced   int    `json:"list_unpriced"`
}

func newCostLine(c *pricingapi.CallCost) *costLine {
	if c == nil {
		return nil
	}
	out := &costLine{Currency: c.Currency, PriceVersion: c.PriceVersion}
	for _, a := range c.Attempts {
		line := costLineAttempt{Seq: a.Seq, CostMicros: a.CostMicros, ListCostMicros: a.ListCostMicros}
		if a.PriceSource != "" {
			line.PriceSource = &a.PriceSource
		}
		out.Attempts = append(out.Attempts, line)
	}
	for _, o := range c.Omitted {
		out.Omitted = append(out.Omitted, costLineOmitted(o))
	}
	return out
}

func (l *costLine) callCost(r contract.Record) *pricingapi.CallCost {
	if l == nil || r.Call == nil || len(l.Attempts)+len(l.Omitted) == 0 {
		return nil
	}
	out := &pricingapi.CallCost{Currency: l.Currency, PriceVersion: l.PriceVersion}
	for _, line := range l.Attempts {
		a := pricingapi.AttemptCost{Seq: line.Seq, CostMicros: line.CostMicros, ListCostMicros: line.ListCostMicros}
		if line.PriceSource != nil {
			a.PriceSource = *line.PriceSource
		}
		for i := range r.Call.Attempts {
			if try := &r.Call.Attempts[i]; try.Seq == line.Seq {
				a.Account, a.Adapter = try.Account, try.Adapter
			}
		}
		out.Attempts = append(out.Attempts, a)
	}
	for _, o := range l.Omitted {
		out.Omitted = append(out.Omitted, pricingapi.OmittedCost(o))
	}
	return out
}

func (s *store) sealedCost(r contract.Record) *pricingapi.CallCost {
	if s.costs == nil || r.Kind != contract.RecordCallEnd || r.DirectKey || r.Call.CacheHit {
		return nil
	}
	sealed, ok := s.costs.Lookup(r.CallID)
	if !ok {
		return nil
	}
	kept := make(map[int]bool, len(r.Call.Attempts))
	for i := range r.Call.Attempts {
		kept[r.Call.Attempts[i].Seq] = true
	}
	cost := sealed.Fold(func(seq int) bool { return kept[seq] })
	if len(cost.Attempts)+len(cost.Omitted) == 0 {
		return nil
	}
	return &cost
}

const (
	costNull uint32 = math.MaxUint32 - iota
	costWide
)

const (
	costColumn = iota
	listColumn
	costColumns
)

type callCosts struct {
	amounts [][costColumns]uint32
	wide    []wideCost
	tags    []costTag
	omitted []omittedCost
}

type wideCost struct {
	at     int
	micros int64
}

type costTag struct{ currency, version, source uint32 }

type omittedCost struct {
	row                              int
	tag, account, adapter            uint32
	attempts, unpriced, listUnpriced int
	cost, list                       int64
}

func (b *callBuilder) costs() *callCosts {
	if b.f.costs == nil {
		b.f.costs, b.tags = &callCosts{tags: []costTag{{}}}, map[costTag]uint32{}
	}
	return b.f.costs
}

func (b *callBuilder) costTag(c *pricingapi.CallFacts, source string) uint32 {
	costs := b.costs()
	return intern(b, b.tags, &costs.tags, costTag{currency: b.str(c.Currency), version: b.str(c.PriceVersion), source: b.str(source)})
}

func (b *callBuilder) attemptCost(c *pricingapi.CallFacts, a *pricingapi.AttemptFacts) uint32 {
	if !a.Recorded {
		return 0
	}
	costs, at := b.costs(), len(b.f.attempts)
	costs.amounts = append(costs.amounts, make([][costColumns]uint32, at-len(costs.amounts))...)
	costs.amounts = append(costs.amounts, [costColumns]uint32{costColumn: costs.pack(at, costColumn, a.Cost), listColumn: costs.pack(at, listColumn, a.ListCost)})
	return b.costTag(c, a.PriceSource)
}

func (b *callBuilder) omittedCosts(row int, c *pricingapi.CallFacts) {
	for _, o := range c.Omitted {
		costs := b.costs()
		costs.omitted = append(costs.omitted, omittedCost{
			row: row, tag: b.costTag(c, ""), account: b.str(o.Account), adapter: b.str(o.Adapter),
			attempts: o.Attempts, unpriced: o.Unpriced, listUnpriced: o.ListUnpriced, cost: o.CostMicros, list: o.ListCostMicros,
		})
	}
}

func (c *callCosts) pack(at, column int, a pricingapi.Amount) uint32 {
	switch {
	case !a.Known:
		return costNull
	case a.Micros < 0 || a.Micros >= int64(costWide):
		c.wide = append(c.wide, wideCost{at: at*costColumns + column, micros: a.Micros})
		return costWide
	}
	return uint32(a.Micros)
}

func (c *callCosts) amount(at, column int) pricingapi.Amount {
	switch n := c.amounts[at][column]; n {
	case costNull:
		return pricingapi.Amount{}
	case costWide:
		i, _ := slices.BinarySearchFunc(c.wide, at*costColumns+column, func(w wideCost, key int) int { return cmp.Compare(w.at, key) })
		return pricingapi.Known(c.wide[i].micros)
	default:
		return pricingapi.Known(int64(n))
	}
}

func (c *callCosts) clipped() *callCosts {
	if c == nil {
		return nil
	}
	return &callCosts{amounts: slices.Clone(c.amounts), wide: slices.Clone(c.wide), tags: slices.Clone(c.tags), omitted: slices.Clone(c.omitted)}
}

func (v callView) omittedCosts() []omittedCost {
	if !v.flag(callHasCost) || len(v.f.costs.omitted) == 0 {
		return nil
	}
	all := v.f.costs.omitted
	bound := func(row int) int {
		i, _ := slices.BinarySearchFunc(all, row, func(o omittedCost, row int) int { return cmp.Compare(o.row, row) })
		return i
	}
	return all[bound(v.i):bound(v.i+1)]
}

func (v callView) counted(list []callUsage) bool {
	for i := range list {
		if list[i].value > 0 {
			return true
		}
	}
	return false
}

type costReader struct {
	currency string
	facts    pricingapi.CallFacts
}

func newCostReader(currency string) *costReader {
	if currency == "" {
		return nil
	}
	return &costReader{currency: currency}
}

func (c *costReader) load(v callView) {
	if c == nil {
		return
	}
	f := &c.facts
	*f = pricingapi.CallFacts{
		CacheHit: v.flag(callCacheHit), DirectKey: v.flag(callDirectKey), Success: v.outcome() == contract.OutcomeSuccess, Metered: v.counted(v.usageList()),
		Attempts: f.Attempts[:0], Omitted: f.Omitted[:0],
	}
	costs, first := v.f.costs, int(v.firstOf(func(r *callRow) uint32 { return r.attemptEnd }))
	attempts := v.attemptList()
	for k := range attempts {
		a, try := &attempts[k], v.try(&attempts[k])
		x := pricingapi.AttemptFacts{Account: v.s(try.account), Adapter: v.s(try.adapter), Category: v.s(try.category)}
		if try.cost == 0 {
			x.Metered = v.counted(v.attemptUsage(a))
		} else {
			tag := costs.tags[try.cost]
			x.Metered, x.Recorded = true, true
			x.Cost, x.ListCost, x.PriceSource = costs.amount(first+k, costColumn), costs.amount(first+k, listColumn), v.s(tag.source)
			f.Currency, f.PriceVersion = v.s(tag.currency), v.s(tag.version)
		}
		f.Attempts = append(f.Attempts, x)
	}
	for _, o := range v.omittedCosts() {
		tag := costs.tags[o.tag]
		f.Currency, f.PriceVersion = v.s(tag.currency), v.s(tag.version)
		f.Omitted = append(f.Omitted, pricingapi.OmittedCost{Account: v.s(o.account), Adapter: v.s(o.adapter), Attempts: o.attempts, CostMicros: o.cost, ListCostMicros: o.list, Unpriced: o.unpriced, ListUnpriced: o.listUnpriced})
	}
}

func (c *costReader) evaluate(in pricingapi.Subset) pricingapi.Evaluation {
	if c == nil {
		return pricingapi.Evaluation{}
	}
	return pricingapi.Evaluate(c.currency, c.facts, in)
}

func (c *costReader) whole(v callView) pricingapi.Evaluation {
	c.load(v)
	return c.evaluate(pricingapi.Subset{})
}

func (v callView) callCost(attempts []contract.AttemptRecord) *pricingapi.CallCost {
	if !v.flag(callHasCost) {
		return nil
	}
	var c costReader
	c.load(v)
	out := &pricingapi.CallCost{Currency: c.facts.Currency, PriceVersion: c.facts.PriceVersion, Omitted: c.facts.Omitted}
	for k, a := range c.facts.Attempts {
		if a.Recorded {
			out.Attempts = append(out.Attempts, pricingapi.AttemptCost{Seq: attempts[k].Seq, Account: a.Account, Adapter: a.Adapter, CostMicros: a.Cost.Pointer(), ListCostMicros: a.ListCost.Pointer(), PriceSource: a.PriceSource})
		}
	}
	return out
}

func hasCost(c *pricingapi.CallFacts) bool {
	return len(c.Omitted) > 0 || slices.ContainsFunc(c.Attempts, func(a pricingapi.AttemptFacts) bool { return a.Recorded })
}

type costCounter struct {
	total, pending uint64
	last           time.Time
}

func (s *store) countCost(c *costCounter, message string) {
	s.noteCost(c, message).emit()
}

func (s *store) noteCost(c *costCounter, message string) *warnNote {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	c.total++
	c.pending++
	if !c.last.IsZero() && now.Sub(c.last) < warnInterval {
		return nil
	}
	note := &warnNote{message: message, operation: "cost", failures: c.pending}
	c.pending, c.last = 0, now
	return note
}
