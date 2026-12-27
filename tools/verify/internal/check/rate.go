package check

import (
	"slices"
	"sort"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	rateBase    = time.Minute
	rateLongest = 30 * time.Minute
	rateForget  = 30 * time.Minute
	waitLongest = time.Hour
)

type Batch struct {
	Account string
	Model   string
	From    int64
	To      int64
	Rows    []*record.Upstream
	Records []*record.LedgerRecord
	Rests   []time.Duration
	Steps   []int
}

func (b *Batch) Drawn() bool {
	return !slices.ContainsFunc(b.Rows, func(u *record.Upstream) bool { return u.Draw == nil || !fakeup.Seeded(u.Draw.Mode) })
}

func RateRest(step, retryAfter int) time.Duration {
	d := rateLongest
	if step-1 < 10 {
		d = min(rateBase<<(step-1), rateLongest)
	}
	if said := min(time.Duration(retryAfter)*time.Second, waitLongest); said > 0 && said >= d {
		d = said
	}
	return d
}

type rateMark struct {
	until time.Time
	rate  bool
	step  int
}

func (m rateMark) next(now time.Time) int {
	switch {
	case !m.rate || m.step <= 0:
		return 1
	case now.Before(m.until):
		return m.step
	case now.Sub(m.until) < rateForget:
		return m.step + 1
	}
	return 1
}

func hint(u *record.Upstream) int {
	if u.Draw == nil {
		return fakeup.RetryAfter(record.Mode{})
	}
	return fakeup.RetryAfter(u.Draw.Mode)
}

func RateBatches(in Input) []*Batch {
	bs, _ := (&world{in: in}).rateBatches(&examples{})
	return bs
}

func (w *world) rateBatches(bad *examples) ([]*Batch, int) {
	byKey := map[string][]*record.Upstream{}
	for i := range w.in.Upstream {
		if u := &w.in.Upstream[i]; u.Status == 429 {
			byKey[u.Account] = append(byKey[u.Account], u)
		}
	}
	gap := int64(w.in.Params.BurstGap)
	var batches []*Batch
	for _, key := range sortedKeys(byKey) {
		us := byKey[key]
		sort.SliceStable(us, func(i, j int) bool { return us[i].ArriveNS < us[j].ArriveNS })
		for i := 0; i < len(us); {
			j := i
			for j+1 < len(us) && us[j+1].ArriveNS-us[j].ArriveNS <= gap {
				j++
			}
			end := us[i].EndNS
			for k := i; k <= j; k++ {
				end = max(end, us[k].EndNS)
			}
			batches = append(batches, &Batch{Account: us[i].Account, Model: us[i].Model, From: us[i].ArriveNS, To: end + gap, Rows: us[i : j+1]})
			i = j + 1
		}
	}
	var changes []*record.LedgerRecord
	for k := range w.in.Ledger {
		if r := &w.in.Ledger[k]; r.Kind == "account_change" && r.AccountChange != nil {
			changes = append(changes, r)
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].AccountChange.Order < changes[j].AccountChange.Order })
	marks := map[string]*rateMark{}
	records := 0
	for _, r := range changes {
		c := r.AccountChange
		m := marks[r.AccountID]
		if m == nil {
			m = &rateMark{}
			marks[r.AccountID] = m
		}
		switch {
		case c.Reason == "rate_limit" && (c.Transition == "cooldown" || c.Transition == "model_cooldown"):
			records++
			w.rateRecord(r, m, batches, bad)
		case c.Transition == "cooldown" && !c.Until.IsZero():
			m.until, m.rate, m.step = c.Until, false, 0
		case c.Transition == "credential_locked":
			m.rate = false
		}
	}
	return batches, records
}

func (w *world) rateRecord(r *record.LedgerRecord, m *rateMark, batches []*Batch, bad *examples) {
	c := r.AccountChange
	at := w.rel(r.At)
	scoped := c.Transition != "cooldown" || c.Model != ""
	if scoped {
		bad.add("%s %s(rate_limit) at %.2fs with scope %q: a 429 from the fixture rests the whole account (godwit's pushback rule)", r.AccountID, c.Transition, float64(at)/1e9, c.Model)
	}
	var b *Batch
	for _, x := range batches {
		if x.Account == r.AccountID && at >= x.From && at <= x.To {
			b = x
			break
		}
	}
	if b == nil {
		bad.add("%s rate_limit %s at %.2fs matches no batch of 429s", r.AccountID, c.Transition, float64(at)/1e9)
		return
	}
	rest := c.Until.Sub(r.At)
	b.Records, b.Rests = append(b.Records, r), append(b.Rests, rest)
	if scoped {
		b.Steps = append(b.Steps, m.next(r.At))
		return
	}
	hints := map[int]bool{}
	for _, u := range b.Rows {
		hints[hint(u)] = true
	}
	step, fits := m.next(r.At), false
	for _, n := range []int{m.next(r.At), m.next(r.At.Add(-w.in.Params.Timer))} {
		for h := range hints {
			if !fits && (rest-RateRest(n, h)).Abs() <= w.in.Params.Slack {
				step, fits = n, true
			}
		}
	}
	b.Steps = append(b.Steps, step)
	if !fits {
		bad.add("%s rested %s at %.2fs, rate step %d after its history gives %s (Retry-After %ds)", r.AccountID, rest.Round(time.Second), float64(at)/1e9, step, RateRest(step, hint(b.Rows[0])), hint(b.Rows[0]))
	}
	m.until, m.rate, m.step = c.Until, true, step
}
