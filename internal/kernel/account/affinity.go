package account

import (
	"cmp"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	affinityCap  = 50000
	affinityLeft = affinityCap * 3 / 4
)

type affinityEntry struct {
	rec contract.AffinityRecord
	seq uint64
}

func (e affinityEntry) before(o affinityEntry) bool {
	if c := e.rec.At.Compare(o.rec.At); c != 0 {
		return c > 0
	}
	return e.seq < o.seq
}

func (t *Table) Affinity(key string, now time.Time) (contract.AffinityRecord, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.affinities[key]
	if !ok || now.Sub(e.rec.At) > affinityKeep {
		return contract.AffinityRecord{}, false
	}
	return e.rec, true
}

func (t *Table) PutAffinity(rec contract.AffinityRecord, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.putAffinity(rec)
	if len(t.affinities) > affinityCap {
		t.trimAffinities(now)
	}
	t.notify()
}

func (t *Table) trimAffinities(now time.Time) {
	type aged struct {
		key string
		at  time.Time
		seq uint64
	}
	var kept []aged
	for k, e := range t.affinities {
		if now.Sub(e.rec.At) > affinityKeep {
			delete(t.affinities, k)
			continue
		}
		kept = append(kept, aged{k, e.rec.At, e.seq})
	}
	if len(kept) <= affinityCap {
		return
	}
	slices.SortFunc(kept, func(a, b aged) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return cmp.Compare(b.seq, a.seq)
	})
	for _, o := range kept[affinityLeft:] {
		delete(t.affinities, o.key)
	}
}

func (t *Table) putAffinity(rec contract.AffinityRecord) {
	t.affinitySeq++
	t.affinities[rec.Session] = affinityEntry{rec: rec, seq: t.affinitySeq}
}

func (t *Table) DropAffinity(key, accountID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.affinities[key]; !ok || e.rec.AccountID != accountID {
		return false
	}
	delete(t.affinities, key)
	t.notify()
	return true
}
