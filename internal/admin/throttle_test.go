package admin

import (
	"fmt"
	"testing"
	"time"
)

func fail(t *throttle, key string, now time.Time) bool {
	t.hold(key, now)
	return t.release(key, now, true, false)
}

func TestThrottleLimitsMatchTheDecision(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	if h.signIns.limit != 5 || h.signIns.capacity != 8192 || h.signIns.ban != 15*time.Minute || h.signIns.window != 0 {
		t.Fatal("sign-in table", h.signIns.limit, h.signIns.capacity)
	}
	if h.usernames.limit != 10 || h.usernames.capacity != 4096 || h.usernames.ban != 15*time.Minute || h.usernames.window != 15*time.Minute {
		t.Fatal("username table", h.usernames.limit, h.usernames.capacity)
	}
	if maxPeers != 4096 || cap(h.hashing) != 4 || hashWait != 2*time.Second {
		t.Fatal("peer table or hashing slots")
	}
}

func TestThrottleEvictsTheIdlestUnbannedEntryAndRefusesWhenAllAreBanned(t *testing.T) {
	now := time.Unix(1000, 0)
	table := newThrottle(1, 3, 0, 15*time.Minute)
	table.limit = 2
	for i := range 3 {
		fail(&table, fmt.Sprint(i), now.Add(time.Duration(i)*time.Second))
	}
	if !fail(&table, "0", now.Add(4*time.Second)) {
		t.Fatal("second failure did not ban")
	}
	now = now.Add(5 * time.Second)
	if _, _, banned := table.blocked("new", now); banned {
		t.Fatal("a table with idle entries refused a new key")
	}
	fail(&table, "new", now)
	if len(table.entries) != 3 || table.entries["1"] != nil || table.entries["0"] == nil || table.entries["2"] == nil {
		t.Fatal("the wrong entry was evicted")
	}
	fail(&table, "2", now)
	fail(&table, "new", now)
	retry, full, banned := table.blocked("late", now)
	if !full || !banned || retry != time.Minute {
		t.Fatal("a fully banned table admitted a new key", retry, full, banned)
	}
	if retry, full, banned := table.blocked("2", now); full || !banned || retry != 15*time.Minute {
		t.Fatal("known key", retry, full, banned)
	}
	if !table.announceFull(now) || table.announceFull(now.Add(9*time.Minute)) || !table.announceFull(now.Add(10*time.Minute)) {
		t.Fatal("the full table notice is not limited to one per ten minutes")
	}
	if _, _, banned := table.blocked("late", now.Add(15*time.Minute)); banned {
		t.Fatal("the table stayed full after the bans ended")
	}
	table.sweep(now.Add(time.Hour))
	if len(table.entries) != 3 {
		t.Fatal("entries idle for less than two hours were removed")
	}
	table.sweep(now.Add(3 * time.Hour))
	if len(table.entries) != 0 {
		t.Fatal("idle entries survived the sweep")
	}
}

func TestThrottleWindowSlides(t *testing.T) {
	now := time.Unix(1000, 0)
	table := newThrottle(3, 10, 15*time.Minute, 15*time.Minute)
	fail(&table, "u", now)
	fail(&table, "u", now.Add(10*time.Minute))
	if fail(&table, "u", now.Add(15*time.Minute)) {
		t.Fatal("a failure outside the window still counted")
	}
	if !fail(&table, "u", now.Add(16*time.Minute)) {
		t.Fatal("three failures inside the window did not lock")
	}
	if _, _, banned := table.blocked("u", now.Add(31*time.Minute-time.Second)); !banned {
		t.Fatal("the lock ended early")
	}
	if _, _, banned := table.blocked("u", now.Add(31*time.Minute)); banned {
		t.Fatal("the lock did not end")
	}
}
