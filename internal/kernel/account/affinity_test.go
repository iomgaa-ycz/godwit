package account

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestAffinityPutGetDrop(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	pending(tb)
	rec := contract.AffinityRecord{Session: "m|s", AccountID: "a", Model: "m", Turn: 3, CacheRead: 1500, CacheWrite: 20, At: t0}
	tb.PutAffinity(rec, t0)
	if !pending(tb) {
		t.Error("a record put gave no change notice")
	}
	if got, ok := tb.Affinity("m|s", t0.Add(time.Minute)); !ok || got != rec {
		t.Fatalf("Affinity = %+v, %v; want the record %+v", got, ok, rec)
	}
	if _, ok := tb.Affinity("m|other", t0); ok {
		t.Error("a record for a key nobody put")
	}

	if _, ok := tb.Affinity("m|s", t0.Add(24*time.Hour)); !ok {
		t.Error("a record exactly 24 hours old is gone")
	}
	if _, ok := tb.Affinity("m|s", t0.Add(24*time.Hour+time.Nanosecond)); ok {
		t.Error("a record over 24 hours old is still there")
	}

	if tb.DropAffinity("m|s", "b") || tb.DropAffinity("m|nothing", "a") {
		t.Error("a record was dropped for an account it does not name, or for a key nobody put")
	}
	if pending(tb) {
		t.Error("a drop that dropped nothing gave a change notice")
	}
	if !tb.DropAffinity("m|s", "a") {
		t.Fatal("the record of a was not dropped by a")
	}
	if !pending(tb) {
		t.Error("a record dropped gave no change notice")
	}
	if _, ok := tb.Affinity("m|s", t0); ok {
		t.Error("the record is still there after it was dropped")
	}
}

func TestAffinityPutReplaces(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	tb.PutAffinity(contract.AffinityRecord{Session: "m|s", AccountID: "a", At: t0}, t0)
	tb.PutAffinity(contract.AffinityRecord{Session: "m|s", AccountID: "b", At: t0.Add(time.Minute)}, t0.Add(time.Minute))
	got := tb.Snapshot(t0.Add(time.Minute)).Affinities
	if len(got) != 1 || got[0].AccountID != "b" {
		t.Fatalf("records %+v, want the one of b alone", got)
	}
}

func putMany(tb *Table, n int, start time.Time) {
	for i := range n {
		at := start.Add(time.Duration(i) * time.Second)
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("m|s%d", i), AccountID: "a", At: at}, at)
	}
}

func held(tb *Table, i int) bool {
	_, ok := tb.affinities[fmt.Sprintf("m|s%d", i)]
	return ok
}

func TestAffinityCapDropsTheOldest(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	putMany(tb, 50000, t0)
	if n := len(tb.affinities); n != 50000 {
		t.Fatalf("%d records, want 50000, none dropped yet", n)
	}
	putMany(tb, 50001, t0)
	if n := len(tb.affinities); n != 37500 {
		t.Fatalf("%d records, want 37500 left", n)
	}
	if held(tb, 12500) || !held(tb, 12501) || !held(tb, 50000) {
		t.Errorf("held: s12500 %v, s12501 %v, s50000 %v; want false, true, true: the oldest go", held(tb, 12500), held(tb, 12501), held(tb, 50000))
	}
}

func TestAffinityCapDropsTheFirstOfOneTime(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	for i := range 50001 {
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("m|s%d", i), AccountID: "a", At: t0}, t0)
	}
	if n := len(tb.affinities); n != 37500 {
		t.Fatalf("%d records, want 37500 left", n)
	}
	if held(tb, 12500) || !held(tb, 12501) || !held(tb, 50000) {
		t.Errorf("held: s12500 %v, s12501 %v, s50000 %v; want false, true, true", held(tb, 12500), held(tb, 12501), held(tb, 50000))
	}
}

func TestAffinityCapDropsTheExpiredFirst(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	now := t0.Add(48 * time.Hour)
	for i := range 100 {
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("old%d", i), AccountID: "a", At: now.Add(-25 * time.Hour)}, now)
	}
	for i := range 49901 {
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("m|s%d", i), AccountID: "a", At: now}, now)
	}
	if n := len(tb.affinities); n != 49901 {
		t.Fatalf("%d records, want 49901: the 100 old ones dropped and no new one", n)
	}
	if !held(tb, 0) || !held(tb, 49900) {
		t.Error("a fresh record was dropped")
	}
}

func TestSnapshotShrinksTheTable(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	for i := range 20000 {
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("m|old%d", i), AccountID: "a", At: t0}, t0)
	}
	later := t0.Add(30 * time.Hour)
	for i := range 10 {
		tb.PutAffinity(contract.AffinityRecord{Session: fmt.Sprintf("m|new%d", i), AccountID: "a", At: later}, later)
	}
	if got := tb.Snapshot(later).Affinities; len(got) != 10 {
		t.Errorf("Snapshot has %d records, want the 10 new", len(got))
	}
	if n := len(tb.affinities); n != 10 {
		t.Errorf("the table holds %d records after the Snapshot, want 10", n)
	}
}

func TestSnapshotOfAFullTableIsBounded(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	putMany(tb, 50000, t0)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := tb.Snapshot(t0.Add(time.Hour)).Affinities
	runtime.ReadMemStats(&after)
	if len(got) != 512 || got[0].Session != "m|s49999" || got[511].Session != "m|s49488" {
		t.Fatalf("Snapshot has %d records, from %q to %q; want 512, from m|s49999 to m|s49488", len(got), got[0].Session, got[len(got)-1].Session)
	}
	for i := 1; i < len(got); i++ {
		if !got[i].At.Before(got[i-1].At) {
			t.Fatalf("record %d is not older than record %d", i, i-1)
		}
	}
	if d := after.TotalAlloc - before.TotalAlloc; d > 1<<20 {
		t.Errorf("Snapshot allocated %d bytes for a table of 50000 records, want under 1 MB", d)
	}
}

func TestRestoreAffinityKeepsTheNewer(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	tb.PutAffinity(contract.AffinityRecord{Session: "m|s", AccountID: "a", At: t0.Add(time.Hour)}, t0.Add(time.Hour))
	older := contract.AffinityRecord{Session: "m|s", AccountID: "b", At: t0}
	if res := tb.Restore(contract.State{Affinities: []contract.AffinityRecord{older}}, t0.Add(time.Hour)); res.Placed != 1 {
		t.Fatalf("Restore = %+v", res)
	}
	if got, _ := tb.Affinity("m|s", t0.Add(time.Hour)); got.AccountID != "a" {
		t.Errorf("the saved older record replaced the held one: %+v", got)
	}
	newer := contract.AffinityRecord{Session: "m|s", AccountID: "b", At: t0.Add(2 * time.Hour)}
	tb.Restore(contract.State{Affinities: []contract.AffinityRecord{newer}}, t0.Add(2*time.Hour))
	if got, _ := tb.Affinity("m|s", t0.Add(2*time.Hour)); got.AccountID != "b" {
		t.Errorf("the saved newer record did not replace the held one: %+v", got)
	}
}
