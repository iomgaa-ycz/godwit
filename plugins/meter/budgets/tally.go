package budgets

import (
	"math/bits"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	assumedOutput  = 1024
	trustedOutputs = 10
	microsPerUnit  = 1_000_000

	attemptLine = "attempt"
	requestLine = "request"
)

type tokenCounts struct {
	Input        int64 `json:"input_tokens"`
	Output       int64 `json:"output_tokens"`
	CacheRead    int64 `json:"cache_read_tokens"`
	CacheWrite   int64 `json:"cache_write_tokens"`
	CacheWrite1h int64 `json:"cache_write_1h_tokens"`
}

type charge struct {
	Budget   string `json:"budget"`
	Metric   string `json:"metric"`
	Currency string `json:"currency,omitzero"`
	Amount   int64  `json:"amount"`
}

type countLine struct {
	Version        int          `json:"version"`
	Type           string       `json:"type"`
	ProcessStart   time.Time    `json:"process_start"`
	CallID         string       `json:"call_id"`
	Seq            int          `json:"seq,omitzero"`
	At             time.Time    `json:"at"`
	Project        string       `json:"project"`
	KeyID          string       `json:"key_id"`
	ParentKeyID    string       `json:"parent_key_id"`
	UserID         string       `json:"user_id"`
	Model          string       `json:"model"`
	DirectKey      bool         `json:"direct_key"`
	CacheHit       bool         `json:"cache_hit,omitzero"`
	Estimated      bool         `json:"estimated,omitzero"`
	Usage          *tokenCounts `json:"usage,omitzero"`
	StandardTokens int64        `json:"standard_tokens"`
	ListCostMicros *int64       `json:"list_cost_micros"`
	Currency       string       `json:"currency"`
	Charges        []charge     `json:"charges,omitzero"`
}

func (l *countLine) owner() owner {
	return owner{project: l.Project, key: l.KeyID, parent: l.ParentKeyID, user: l.UserID}
}

func (l *countLine) moneyCurrency() string {
	if l.Currency != "" {
		return l.Currency
	}
	for _, c := range l.Charges {
		if c.Currency != "" {
			return c.Currency
		}
	}
	return ""
}

func (l *countLine) amountFor(r *rule) (amount int64, known bool) {
	i := slices.IndexFunc(l.Charges, func(c charge) bool {
		return c.Budget == r.ID && c.Metric == r.Metric && c.Currency == r.CapCurrency
	})
	switch {
	case i >= 0:
		return l.Charges[i].Amount, true
	case r.Metric == budgetsapi.MetricTokens:
		return l.StandardTokens, true
	case l.ListCostMicros == nil || l.Currency != r.CapCurrency:
		return 0, false
	}
	return *l.ListCostMicros, true
}

type outputs struct {
	Tokens   int64 `json:"output_tokens"`
	Attempts int64 `json:"output_attempts"`
}

func (o outputs) plus(b outputs) outputs {
	return outputs{Tokens: plus(o.Tokens, b.Tokens), Attempts: o.Attempts + b.Attempts}
}

func (o outputs) mean() int64 {
	mean, _ := pricingapi.RoundDiv(0, uint64(max(o.Tokens, 0)), uint64(max(o.Attempts, 1)))
	return mean
}

type tally struct {
	start, end time.Time

	used, estimated, unpriced, wouldReject int64
	current, previous                      outputs
}

func plus(a, b int64) int64 {
	sum, _ := pricingapi.AddMicros(a, b)
	return sum
}

func (t *tally) advance(r *rule, at time.Time) {
	if t.end.IsZero() || at.Before(t.end) {
		return
	}
	next := r.begin(at)
	if next.start.Equal(t.end) {
		next.previous = t.current
	}
	*t = next
}

func (t *tally) add(r *rule, l *countLine, counts, averages bool) {
	t.advance(r, l.At)
	if l.At.Before(t.start) {
		return
	}
	if averages && l.Type == attemptLine && l.Usage != nil {
		t.current = t.current.plus(outputs{Tokens: l.Usage.Output, Attempts: 1})
	}
	if !counts || l.At.Before(r.reset) {
		return
	}
	if r.Metric == budgetsapi.MetricRequests {
		if l.Type == requestLine {
			t.used = plus(t.used, 1)
		}
		return
	}
	if l.Type != attemptLine && !l.Estimated {
		return
	}
	amount, known := l.amountFor(r)
	if !known {
		t.unpriced++
		return
	}
	t.used = plus(t.used, amount)
	if l.Estimated {
		t.estimated = plus(t.estimated, amount)
	}
}

func (t *tally) clearCounts() { t.used, t.estimated, t.unpriced, t.wouldReject = 0, 0, 0, 0 }

func (t *tally) absorb(b tally) {
	t.used, t.estimated = plus(t.used, b.used), plus(t.estimated, b.estimated)
	t.unpriced, t.wouldReject = t.unpriced+b.unpriced, t.wouldReject+b.wouldReject
	t.current, t.previous = t.current.plus(b.current), t.previous.plus(b.previous)
	if t.start.IsZero() {
		t.start = b.start
	}
}

func (t *tally) averageOutput() int64 {
	switch {
	case t.current.Attempts >= trustedOutputs:
		return t.current.mean()
	case t.previous.Attempts > 0:
		return t.previous.mean()
	}
	return assumedOutput
}

type rates struct{ input, output int64 }

func ratesFor(price pricingapi.Price, input int64) rates {
	chosen := price.Rates
	for _, t := range price.Tiers {
		if input > t.Above {
			chosen = t.Rates
		}
	}
	return rates{input: chosen.Input, output: chosen.Output}
}

func highestCost(prices []rates, input, output int64) int64 {
	var highest int64
	for _, p := range prices {
		hi, lo := bits.Mul64(uint64(max(input, 0)), uint64(max(p.input, 0)))
		outHi, outLo := bits.Mul64(uint64(max(output, 0)), uint64(max(p.output, 0)))
		lo, carry := bits.Add64(lo, outLo, 0)
		hi, _ = bits.Add64(hi, outHi, carry)
		cost, _ := pricingapi.RoundDiv(hi, lo, microsPerUnit)
		highest = max(highest, cost)
	}
	return highest
}
