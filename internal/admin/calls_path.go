package admin

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type pathAttempt struct {
	Seq, Round int
	Account    string
	Model      string
	Status     int
	Category   contract.Category
	Marks      []contract.FailureMark
	Cooled     *contract.Cooldown
	Breaker    contract.BreakerChange
	Next       string
	Start      time.Time
	Open       bool
}

type pathWait struct {
	Stage    contract.WaitStage
	Account  string
	Start    time.Time
	Duration *time.Duration
}

type pathSkip struct {
	Round   int
	Account string
	Reason  contract.SkipReason
	Cause   string
	Until   time.Time
}

type cooldownJSON struct {
	Scope  string  `json:"scope"`
	Model  *string `json:"model"`
	Reason *string `json:"reason"`
	Until  *string `json:"until"`
}

type effectJSON struct {
	Cooldown *cooldownJSON `json:"cooldown"`
	Breaker  *string       `json:"breaker"`
}

type pathAttemptJSON struct {
	Kind     string      `json:"kind"`
	From     string      `json:"from"`
	To       string      `json:"to"`
	Count    int         `json:"count"`
	Account  *string     `json:"account"`
	Model    *string     `json:"model"`
	Status   *int        `json:"status"`
	Category *string     `json:"category"`
	Marks    []string    `json:"marks"`
	Effect   *effectJSON `json:"effect"`
	Next     *string     `json:"next"`
}

type pathWaitJSON struct {
	Kind       string  `json:"kind"`
	Stage      string  `json:"stage"`
	Account    *string `json:"account"`
	Start      string  `json:"start"`
	DurationMS *int64  `json:"duration_ms"`
}

type pathSkipJSON struct {
	Kind     string   `json:"kind"`
	Round    int      `json:"round"`
	Reason   string   `json:"reason"`
	Cause    *string  `json:"cause"`
	Until    *string  `json:"until"`
	Count    int      `json:"count"`
	Accounts []string `json:"accounts"`
}

func stampOf(t time.Time) string { return t.UTC().Format(recordLayout) }

func cooldownOf(c *contract.Cooldown) *cooldownJSON {
	if c == nil {
		return nil
	}
	reason := account.CooldownReasonClass(c.Reason)
	return &cooldownJSON{Scope: string(c.Scope), Model: textOrNull(c.Model), Reason: &reason, Until: recordTime(c.Until)}
}

func marksOf(marks []contract.FailureMark) []string {
	out := make([]string, len(marks))
	for i, m := range marks {
		out[i] = string(m)
	}
	return out
}

func effectOf(a pathAttempt) *effectJSON {
	if a.Cooled == nil && a.Breaker == "" {
		return nil
	}
	return &effectJSON{Cooldown: cooldownOf(a.Cooled), Breaker: textOrNull(string(a.Breaker))}
}

func effectKey(e *effectJSON) string {
	if e == nil {
		return "-"
	}
	parts := []string{"effect"}
	if c := e.Cooldown; c != nil {
		parts = append(parts, c.Scope, derefText(c.Model), derefText(c.Reason))
	}
	return strings.Join(append(parts, derefText(e.Breaker)), "\x00")
}

func derefText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func attemptKey(a pathAttempt, effect *effectJSON) string {
	marks := marksOf(a.Marks)
	slices.Sort(marks)
	return strings.Join([]string{a.Account, a.Model, strconv.Itoa(a.Status), string(a.Category), strings.Join(marks, ","), effectKey(effect), a.Next}, "\x01")
}

type pathBuilder struct {
	out  []any
	tail *pathAttemptJSON
	seq  int
	key  string
}

func (p *pathBuilder) attempt(a pathAttempt) {
	effect := effectOf(a)
	if a.Open {
		p.tail = nil
		start := stampOf(a.Start)
		p.out = append(p.out, &pathAttemptJSON{Kind: "attempt", From: start, To: start, Count: 1, Account: textOrNull(a.Account), Model: textOrNull(a.Model), Marks: marksOf(a.Marks), Effect: effect})
		return
	}
	key := attemptKey(a, effect)
	if p.tail != nil && p.seq+1 == a.Seq && p.key == key {
		p.tail.To = stampOf(a.Start)
		p.tail.Count++
		if p.tail.Effect != nil && p.tail.Effect.Cooldown != nil && effect != nil && effect.Cooldown != nil {
			p.tail.Effect.Cooldown.Until = effect.Cooldown.Until
		}
		p.seq = a.Seq
		return
	}
	start := stampOf(a.Start)
	item := &pathAttemptJSON{Kind: "attempt", From: start, To: start, Count: 1, Account: textOrNull(a.Account), Model: textOrNull(a.Model), Status: intOrNull(a.Status), Category: textOrNull(string(a.Category)), Marks: marksOf(a.Marks), Effect: effect, Next: textOrNull(a.Next)}
	p.out = append(p.out, item)
	p.tail, p.seq, p.key = item, a.Seq, key
}

func (p *pathBuilder) other(item any) {
	p.tail = nil
	p.out = append(p.out, item)
}

func skipItems(skips []pathSkip, round int) []any {
	var out []any
	index := map[string]*pathSkipJSON{}
	for _, s := range skips {
		if s.Round != round {
			continue
		}
		key := string(s.Reason) + "\x00" + s.Cause
		item := index[key]
		if item == nil {
			item = &pathSkipJSON{Kind: "skip", Round: round, Reason: string(s.Reason), Cause: textOrNull(s.Cause), Accounts: []string{}}
			index[key] = item
			out = append(out, item)
		}
		item.Count++
		if !s.Until.IsZero() && (item.Until == nil || stampOf(s.Until) > *item.Until) {
			item.Until = recordTime(s.Until)
		}
		if s.Account != "" && !slices.Contains(item.Accounts, s.Account) {
			item.Accounts = append(item.Accounts, s.Account)
		}
	}
	return out
}

type pathEntry struct {
	attempt *pathAttempt
	wait    *pathWait
	start   time.Time
}

func buildPath(attempts []pathAttempt, waits []pathWait, skips []pathSkip) []any {
	rounds := map[int]bool{}
	for _, a := range attempts {
		rounds[a.Round] = true
	}
	for _, s := range skips {
		rounds[s.Round] = true
	}
	if len(rounds) == 0 && len(waits) != 0 {
		rounds[0] = true
	}
	order := make([]int, 0, len(rounds))
	for r := range rounds {
		order = append(order, r)
	}
	slices.Sort(order)
	entries := map[int][]pathEntry{}
	for i := range attempts {
		a := &attempts[i]
		entries[a.Round] = append(entries[a.Round], pathEntry{attempt: a, start: a.Start})
	}
	for i := range waits {
		w := &waits[i]
		round := order[0]
		for _, a := range attempts {
			if !a.Start.After(w.Start) {
				round = a.Round
			}
		}
		entries[round] = append(entries[round], pathEntry{wait: w, start: w.Start})
	}
	p := &pathBuilder{out: []any{}}
	for _, round := range order {
		for _, item := range skipItems(skips, round) {
			p.other(item)
		}
		list := entries[round]
		slices.SortStableFunc(list, func(a, b pathEntry) int { return a.start.Compare(b.start) })
		for _, e := range list {
			if e.attempt != nil {
				p.attempt(*e.attempt)
				continue
			}
			item := &pathWaitJSON{Kind: "wait", Stage: string(e.wait.Stage), Account: textOrNull(e.wait.Account), Start: stampOf(e.wait.Start)}
			if e.wait.Duration != nil {
				ms := millis(*e.wait.Duration)
				item.DurationMS = &ms
			}
			p.other(item)
		}
	}
	return p.out
}

func endedPath(c *contract.CallRecord) []any {
	attempts := make([]pathAttempt, len(c.Attempts))
	for i, a := range c.Attempts {
		attempts[i] = pathAttempt{Seq: a.Seq, Round: a.Round, Account: a.Account, Model: a.Model, Status: a.Status, Category: a.Category, Marks: a.Marks, Cooled: a.Cooled, Breaker: a.Breaker, Next: string(a.Next), Start: a.Start}
	}
	waits := make([]pathWait, len(c.Waits))
	for i, w := range c.Waits {
		d := w.Duration
		waits[i] = pathWait{Stage: w.Stage, Account: w.Account, Start: w.Start, Duration: &d}
	}
	skips := make([]pathSkip, len(c.Skips))
	for i, s := range c.Skips {
		skips[i] = pathSkip{Round: s.Round, Account: s.Account, Reason: s.Reason, Cause: s.Cause, Until: s.Until}
	}
	return buildPath(attempts, waits, skips)
}

func runningPath(d ledgerapi.AdminCallDetail) []any {
	attempts := make([]pathAttempt, len(d.Attempts))
	for i, a := range d.Attempts {
		next := ""
		if a.Next != nil {
			next = string(*a.Next)
		}
		attempts[i] = pathAttempt{Seq: a.Seq, Round: a.Round, Account: a.Account, Model: a.Model, Status: a.Status, Category: a.Category, Marks: a.Marks, Cooled: a.Cooled, Breaker: a.Breaker, Next: next, Start: a.Start, Open: a.End == ""}
	}
	waits := make([]pathWait, len(d.Waits))
	for i, w := range d.Waits {
		waits[i] = pathWait{Stage: w.Stage, Account: w.Account, Start: w.Start, Duration: w.Duration}
	}
	skips := make([]pathSkip, len(d.Skips))
	for i, s := range d.Skips {
		skips[i] = pathSkip{Round: s.Round, Account: s.Account, Reason: s.Reason, Cause: s.Cause, Until: s.Until}
	}
	return buildPath(attempts, waits, skips)
}
