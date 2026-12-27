package ledger

import (
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func (b *poolBlock) poolSlowMembers(r *factRow, attempts []factAttempt, exts []factExt) {
	s := b.s
	b.seen = b.seen[:0]
	one := func(seq uint32, account, model uint16, start int64) {
		for _, x := range b.seen {
			if x == seq {
				return
			}
		}
		b.seen = append(b.seen, seq)
		if start >= r.at {
			return
		}
		if b.blind {
			b.slowed = true
			return
		}
		frag := &poolFrag{kind: ledgerapi.PoolEventSlow, account: b.f.strs[account], start: start, end: r.at, models: map[string]string{}}
		callID := string(b.id)
		frag.slow = &poolSlowKey{process: b.proc, callID: callID, seq: int(seq)}
		b.poolOp(poolOp{kind: opFrag, frag: frag})
		b.touched = append(b.touched, frag)
		b.poolEvidence(frag, model)
	}
	for i := range attempts {
		a := &attempts[i]
		if a.firstEvent >= s.threshold || a.watchdogStop {
			one(a.seq, a.account, a.model, a.start)
		}
	}
	for i := range exts {
		x := &exts[i]
		if x.truncated || (x.kind != factSlowest && x.kind != factWatchdog) {
			continue
		}
		if x.kind == factWatchdog || x.value >= s.threshold {
			one(x.seq, x.account, x.model, x.from)
		}
	}
}
