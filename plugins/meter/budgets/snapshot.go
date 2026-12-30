package budgets

import (
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"time"
)

const snapshotFile = "snapshot.json"

type snapshot struct {
	Version  int              `json:"version"`
	At       time.Time        `json:"at"`
	Currency string           `json:"currency"`
	Files    map[string]int64 `json:"files"`
	Budgets  []savedTally     `json:"budgets"`

	taken  []taken
	change uint64
	merge  uint64
}

type taken struct {
	rule  *rule
	tally tally
}

type savedTally struct {
	ID               string    `json:"id"`
	Digest           string    `json:"digest"`
	ResetAt          time.Time `json:"reset_at"`
	CycleStart       time.Time `json:"cycle_start"`
	CycleEnd         time.Time `json:"cycle_end"`
	CountedSince     time.Time `json:"counted_since"`
	Used             int64     `json:"used"`
	Estimated        int64     `json:"estimated"`
	UnpricedAttempts int64     `json:"unpriced_attempts"`
	WouldRejectCalls int64     `json:"would_reject_calls"`
	Current          outputs   `json:"current_cycle"`
	Previous         outputs   `json:"previous_cycle"`
}

func (s savedTally) tally() tally {
	return tally{
		start: s.CycleStart, end: s.CycleEnd, used: s.Used, estimated: s.Estimated,
		unpriced: s.UnpricedAttempts, wouldReject: s.WouldRejectCalls, current: s.Current, previous: s.Previous,
	}
}

func (d *domain) readSnapshot() *snapshot {
	raw, err := d.root.ReadFile(snapshotFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var out snapshot
	if err == nil {
		err = jsonv2.Unmarshal(raw, &out)
	}
	if err == nil && out.Version != storedVersion {
		err = fmt.Errorf("it has format version %d; this version reads format %d", out.Version, storedVersion)
	}
	if err != nil {
		slog.Warn(ID+": the snapshot cannot be used; the budgets are counted again from the count log", "err", err)
		return nil
	}
	return &out
}

func (d *domain) capture(l *countLog) (lines int, writeErrors uint64, shot *snapshot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	set := d.set.Load()
	if l.due && !d.anyWaiting() {
		if d.changes == l.changes {
			l.due = false
			return len(d.pending), d.writeErrors, nil
		}
		shot = &snapshot{Version: storedVersion, At: d.tick(), Currency: set.currency, change: d.changes, merge: d.merges}
		for _, r := range set.rules {
			d.refresh(r.counter, set, shot.At)
			shot.taken = append(shot.taken, taken{rule: r, tally: r.counter.tally})
		}
	}
	return len(d.pending), d.writeErrors, shot
}

func (l *countLog) save(shot *snapshot) error {
	if err := l.writeMeta(""); err != nil {
		return err
	}
	l.domain.mu.Lock()
	shot.Files = maps.Clone(l.domain.sizes)
	l.domain.mu.Unlock()
	shot.Budgets = make([]savedTally, 0, len(shot.taken))
	for _, t := range shot.taken {
		shot.Budgets = append(shot.Budgets, savedTally{
			ID: t.rule.ID, Digest: t.rule.digest(t.rule.reset, t.tally.start), ResetAt: t.rule.reset.UTC(),
			CycleStart: t.tally.start.UTC(), CycleEnd: t.tally.end.UTC(), CountedSince: later(t.tally.start, t.rule.reset).UTC(),
			Used: t.tally.used, Estimated: t.tally.estimated, UnpricedAttempts: t.tally.unpriced, WouldRejectCalls: t.tally.wouldReject,
			Current: t.tally.current, Previous: t.tally.previous,
		})
	}
	if err := l.replace(snapshotFile, shot); err != nil {
		return err
	}
	l.changes, l.merges = shot.change, shot.merge
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
