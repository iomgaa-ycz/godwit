package ledger

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var (
	errPoolBudget   = errors.New("ledger: event derivation exceeds a budget")
	errPoolDecode   = errors.New("ledger: event record decode failed")
	errPoolInternal = errors.New("ledger: event derivation defect")
)

type poolTrigger struct {
	callID string
	seq    int
}

type poolRaw struct {
	frag     *poolFrag
	process  int64
	start    int64
	end      int64
	open     bool
	until    int64
	untils   []int64
	triggers []poolTrigger
}

type poolSlowKey struct {
	process int64
	callID  string
	seq     int
}

type poolFrag struct {
	kind, channel, account string
	raws                   []*poolRaw
	slow                   *poolSlowKey
	start, end             int64
	open                   bool
	models                 map[string]string
	index, event           int
	bit                    uint8
}

type poolProcess struct {
	ns      int64
	started bool
	stopped bool
	stopAt  int64
	lastAt  int64
	changes []poolChange
}

type poolChange struct {
	at, until               int64
	order                   uint64
	seq                     int
	account, callID, reason string
	transition              contract.Transition
	cause                   contract.ChangeCause
}

type poolChan struct{ account, channel string }

type poolFragBuilder struct {
	m         *poolMeter
	now, host int64
	frags     []*poolFrag
	truncated bool
}

type poolState struct {
	open, carry map[poolChan]*poolRaw
}

func poolCooldownKind(reason string) string {
	switch reason {
	case "quota":
		return ledgerapi.PoolEventQuota
	case "rate_limit":
		return ledgerapi.PoolEventRateLimit
	case "source_dead":
		return ledgerapi.PoolEventDown
	}
	return ""
}

type poolPick struct {
	t *eventTable
	e *eventEntry
}

func poolReadProcesses(ctx context.Context, snap *snapshot, limit int) ([]*poolProcess, error) {
	fail := func(err error) ([]*poolProcess, error) {
		switch {
		case ctx.Err() != nil:
			return nil, fmt.Errorf("ledger: derive events: %w", ctx.Err())
		case errors.Is(err, errEventBudget):
			return nil, fmt.Errorf("%w: records", errPoolBudget)
		}
		return nil, fmt.Errorf("%w: %w", errPoolDecode, err)
	}
	if limit < 0 {
		return fail(errEventBudget)
	}
	floor := snap.events.tableFloor()
	var picks []poolPick
	take := func(t *eventTable) {
		for i := range t.rows {
			e := &t.rows[i]
			v := t.versions[e.version]
			if snap.retained(v.day, v.generation, v.segment, e.offset) && (floor == nil || e.compare(floor) > 0) {
				picks = append(picks, poolPick{t, e})
			}
		}
	}
	for i, b := range snap.events.blocks {
		if i%eventSourceBatch == 0 && ctx.Err() != nil {
			return fail(ctx.Err())
		}
		if !snap.eventBlockRelevant(b, ledgerapi.Window{}) {
			continue
		}
		t, err := snap.events.table(b)
		if err != nil {
			return fail(err)
		}
		take(t)
	}
	var tail []eventRow
	for i := range snap.events.tail {
		if t := &snap.events.tail[i]; snap.retained(t.day, t.generation, t.segment, t.offset) && snap.events.above(t.key) {
			row, err := t.decode()
			if err != nil {
				return fail(err)
			}
			tail = append(tail, row)
		}
	}
	take(newEventTable(tail))
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if len(picks) > limit {
		return fail(errEventBudget)
	}
	slices.SortFunc(picks, func(a, b poolPick) int { return a.e.compare(b.e) })
	byStart := map[int64]*poolProcess{}
	for _, pk := range picks {
		e, strs := pk.e, pk.t.strs
		p := byStart[e.ns]
		if p == nil {
			p = &poolProcess{ns: e.ns}
			byStart[e.ns] = p
		}
		switch e.class {
		case tableStarted:
			p.started = true
		case tableStopped:
			p.stopped, p.stopAt = true, e.at
		case tableChange:
			order := e.order
			if e.extra > 0 {
				order = pk.t.orders[e.extra-1]
			}
			p.changes = append(p.changes, poolChange{
				at: e.at, until: e.until, order: order, seq: e.seq, account: strs[e.account], callID: strs[e.callID],
				transition: contract.Transition(strs[e.transition]), reason: strs[e.reason], cause: contract.ChangeCause(strs[e.cause]),
			})
		}
	}
	out := make([]*poolProcess, 0, len(byStart))
	for _, p := range byStart {
		slices.SortStableFunc(p.changes, func(a, b poolChange) int { return cmp.Compare(a.order, b.order) })
		if n := len(p.changes); n > 0 {
			p.lastAt = p.changes[n-1].at
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b *poolProcess) int { return cmp.Compare(a.ns, b.ns) })
	return out, nil
}

func (b *poolFragBuilder) poolBuild(procs []*poolProcess) error {
	state := &poolState{open: map[poolChan]*poolRaw{}, carry: map[poolChan]*poolRaw{}}
	for _, p := range procs {
		if err := b.m.poolTick(); err != nil {
			return err
		}
		state.open = map[poolChan]*poolRaw{}
		for i := range p.changes {
			if err := b.m.poolTick(); err != nil {
				return err
			}
			if err := b.poolApply(p, state, &p.changes[i]); err != nil {
				return err
			}
		}
		for _, raw := range state.carry {
			b.poolTruncate(raw, p.ns)
		}
		state.carry = map[poolChan]*poolRaw{}
		current := p.ns == b.host
		for key, raw := range state.open {
			b.poolLeave(p, state, key, raw, current)
		}
	}
	for _, raw := range state.carry {
		b.poolTruncate(raw, b.now)
	}
	return nil
}

func (b *poolFragBuilder) poolLeave(p *poolProcess, st *poolState, key poolChan, raw *poolRaw, current bool) {
	switch {
	case key.channel == ledgerapi.ChannelBreaker && current:
	case key.channel == ledgerapi.ChannelBreaker && p.stopped:
		b.poolClose(st, raw, p.stopAt)
	case key.channel == ledgerapi.ChannelBreaker:
		b.poolClose(st, raw, p.lastAt)
	case current && key.channel == ledgerapi.ChannelCooldown && raw.until != 0 && raw.until <= b.now:
		b.poolClose(st, raw, raw.until)
	case current:
	default:
		st.carry[key] = raw
	}
}

func (b *poolFragBuilder) poolTruncate(raw *poolRaw, boundary int64) {
	if raw.until != 0 && raw.until <= boundary {
		raw.end = raw.until
	} else {
		raw.end = boundary
		b.truncated = true
	}
	raw.open = false
}

func (b *poolFragBuilder) poolClose(st *poolState, raw *poolRaw, at int64) {
	if raw.until != 0 && raw.until < at {
		at = raw.until
	}
	raw.end, raw.open = at, false
	delete(st.open, poolChan{raw.frag.account, raw.frag.channel})
}

func (b *poolFragBuilder) poolBegin(p *poolProcess, st *poolState, frag *poolFrag, at int64, rec *poolChange) (*poolRaw, error) {
	raw := &poolRaw{frag: frag, process: p.ns, start: at, open: true}
	if frag.raws == nil {
		b.frags = append(b.frags, frag)
		if err := b.m.poolCharge("fragments", &b.m.fragments, 1, b.m.budget.Fragments); err != nil {
			return nil, err
		}
	}
	frag.raws = append(frag.raws, raw)
	st.open[poolChan{frag.account, frag.channel}] = raw
	raw.poolNote(rec)
	return raw, nil
}

func (r *poolRaw) poolNote(rec *poolChange) {
	if rec.callID != "" {
		r.triggers = append(r.triggers, poolTrigger{rec.callID, rec.seq})
	}
	if u := rec.until; u != 0 && rec.transition == contract.TransitionCooldown {
		r.until = max(r.until, u)
		r.untils = append(r.untils, u)
	}
}

func (b *poolFragBuilder) poolDrop(p *poolProcess, st *poolState, key poolChan) {
	if old := st.carry[key]; old != nil {
		b.poolTruncate(old, p.ns)
		delete(st.carry, key)
	}
}

func (b *poolFragBuilder) poolFresh(p *poolProcess, st *poolState, kind, channel string, rec *poolChange) error {
	frag := &poolFrag{kind: kind, channel: channel, account: rec.account}
	_, err := b.poolBegin(p, st, frag, rec.at, rec)
	return err
}

func (b *poolFragBuilder) poolApply(p *poolProcess, st *poolState, rec *poolChange) error {
	at := rec.at
	key := func(channel string) poolChan { return poolChan{rec.account, channel} }
	switch rec.transition {
	case contract.TransitionCooldown:
		return b.poolCooldown(p, st, rec)
	case contract.TransitionCooldownCleared:
		b.poolDrop(p, st, key(ledgerapi.ChannelCooldown))
		if raw := st.open[key(ledgerapi.ChannelCooldown)]; raw != nil {
			raw.poolNote(rec)
			b.poolClose(st, raw, at)
		}
	case contract.TransitionCredentialLocked:
		return b.poolLock(p, st, ledgerapi.ChannelCredential, ledgerapi.PoolEventLocked, rec)
	case contract.TransitionCredentialUnlocked:
		b.poolDrop(p, st, key(ledgerapi.ChannelCredential))
		if raw := st.open[key(ledgerapi.ChannelCredential)]; raw != nil {
			raw.poolNote(rec)
			b.poolClose(st, raw, at)
		}
	case contract.TransitionBreakerOpened:
		return b.poolLock(p, st, ledgerapi.ChannelBreaker, ledgerapi.PoolEventDown, rec)
	case contract.TransitionBreakerHalfOpen, contract.TransitionBreakerProbeReturned:
		if raw := st.open[key(ledgerapi.ChannelBreaker)]; raw != nil {
			raw.poolNote(rec)
		}
	case contract.TransitionBreakerClosed:
		if raw := st.open[key(ledgerapi.ChannelBreaker)]; raw != nil {
			raw.poolNote(rec)
			b.poolClose(st, raw, at)
		}
	case contract.TransitionAccountChanged:
		if raw := st.open[key(ledgerapi.ChannelBreaker)]; raw != nil {
			b.poolClose(st, raw, at)
		}
	case contract.TransitionAccountRemoved:
		for _, channel := range []string{ledgerapi.ChannelCooldown, ledgerapi.ChannelBreaker, ledgerapi.ChannelCredential} {
			b.poolDrop(p, st, key(channel))
			if raw := st.open[key(channel)]; raw != nil {
				b.poolClose(st, raw, at)
			}
		}
	}
	return nil
}

func (b *poolFragBuilder) poolLock(p *poolProcess, st *poolState, channel, kind string, rec *poolChange) error {
	if raw := st.open[poolChan{rec.account, channel}]; raw != nil {
		raw.poolNote(rec)
		return nil
	}
	if old := st.carry[poolChan{rec.account, channel}]; old != nil && rec.cause == contract.CauseRestored {
		delete(st.carry, poolChan{rec.account, channel})
		return b.poolContinued(p, st, old, rec)
	}
	return b.poolFresh(p, st, kind, channel, rec)
}

func (b *poolFragBuilder) poolContinued(p *poolProcess, st *poolState, old *poolRaw, rec *poolChange) error {
	old.end, old.open = p.ns, false
	_, err := b.poolBegin(p, st, old.frag, rec.at, rec)
	return err
}

func (b *poolFragBuilder) poolCooldown(p *poolProcess, st *poolState, rec *poolChange) error {
	kind, until, at := poolCooldownKind(rec.reason), rec.until, rec.at
	key := poolChan{rec.account, ledgerapi.ChannelCooldown}
	raw := st.open[key]
	if raw == nil {
		if old := st.carry[key]; old != nil && rec.cause == contract.CauseRestored && old.until == until && until > at {
			delete(st.carry, key)
			return b.poolContinued(p, st, old, rec)
		}
		if kind == "" {
			b.poolDrop(p, st, key)
			return nil
		}
		return b.poolFresh(p, st, kind, ledgerapi.ChannelCooldown, rec)
	}
	if raw.frag.kind == kind && raw.until > at {
		raw.poolNote(rec)
		return nil
	}
	b.poolClose(st, raw, at)
	if kind == "" {
		b.poolDrop(p, st, key)
		return nil
	}
	return b.poolFresh(p, st, kind, ledgerapi.ChannelCooldown, rec)
}

func (b *poolFragBuilder) poolFinish() []*poolFrag {
	out := make([]*poolFrag, 0, len(b.frags))
	for _, f := range b.frags {
		for _, raw := range f.raws {
			if raw.open {
				raw.end = b.now
			}
		}
		first, last := f.raws[0], f.raws[len(f.raws)-1]
		f.start, f.end, f.open = first.start, last.end, last.open
		if f.start >= f.end {
			continue
		}
		out = append(out, f)
	}
	return out
}

func poolFragCompare(a, b *poolFrag) int {
	key := func(f *poolFrag) (int64, string, int) {
		if f.slow != nil {
			return f.slow.process, f.slow.callID, f.slow.seq
		}
		return f.raws[0].process, "", 0
	}
	ap, ac, aq := key(a)
	bp, bc, bq := key(b)
	return cmp.Or(
		cmp.Compare(a.start, b.start), strings.Compare(a.kind, b.kind), strings.Compare(a.channel, b.channel),
		strings.Compare(a.account, b.account), cmp.Compare(ap, bp), strings.Compare(ac, bc), cmp.Compare(aq, bq),
	)
}

func (f *poolFrag) canonical() string {
	if f.slow != nil {
		return poolCanonical(f.kind, "", f.account, f.start, f.slow.process, f.slow.callID, f.slow.seq)
	}
	return poolCanonical(f.kind, f.channel, f.account, f.start, f.raws[0].process, "", 0)
}

func poolCanonical(kind, channel, account string, start, process int64, callID string, seq int) string {
	var sb strings.Builder
	sb.WriteString(kind + "|" + channel + "|" + account + "|")
	sb.WriteString(factsTime(start).UTC().Format("2006-01-02T15:04:05.000000000Z") + "|")
	sb.WriteString(callTime(process).UTC().Format("2006-01-02T15:04:05.000000000Z") + "|")
	if callID != "" {
		sb.WriteString(callID + "|" + strconv.Itoa(seq))
	} else {
		sb.WriteString("|")
	}
	return sb.String()
}
