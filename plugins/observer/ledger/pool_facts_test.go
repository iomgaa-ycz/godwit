package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var _ func([]ledgerapi.Summary) (*blockFacts, error) = project

func poolSyntheticRows(n, seed int) []ledgerapi.Summary {
	state := seed
	next := func(n int) int {
		state = (state*1103515245 + 12345) % 2147483648
		return (state / 65536) % n
	}
	rows := make([]ledgerapi.Summary, 0, n)
	pick := func(prefix string) string { return fmt.Sprintf("%s%d", prefix, next(7)) }
	for i := range n {
		start := poolTAt(time.Duration(i) * time.Second)
		s := ledgerapi.Summary{
			Record: contract.Record{
				Kind: contract.RecordCallEnd, At: start.Add(time.Second), CallID: fmt.Sprintf("c%d", i), ProcessStart: poolTAt(0), Outcome: contract.OutcomeSuccess,
				Call: &contract.CallRecord{Start: start, Project: pick("p"), Policy: pick("pol"), Code: pick("code")},
			},
			Day: "d", DayGeneration: 1, Offset: int64(i) * 10, Exact: true, BlockedFailures: next(3),
		}
		c := s.Record.Call
		for k := range next(5) {
			c.Attempts = append(c.Attempts, contract.AttemptRecord{Seq: k + 1, Account: pick("a"), Model: pick("m"), Start: start.Add(time.Duration(k) * time.Millisecond), FirstEvent: time.Duration(next(100)) * time.Second})
		}
		for range next(3) {
			c.Skips = append(c.Skips, contract.SkipRecord{Account: pick("a"), Reason: contract.SkipCooling, Cause: pick("c"), Until: start.Add(time.Hour)})
		}
		for range next(3) {
			stage := []contract.WaitStage{contract.WaitQuotaRestore, contract.WaitRound, contract.WaitAdmission}[next(3)]
			c.Waits = append(c.Waits, contract.WaitRecord{Stage: stage, Account: pick("a"), Start: start, Duration: time.Second})
		}
		if next(3) == 0 {
			c.Summaries = &contract.CallSummaries{Version: 1}
			sm := c.Summaries
			sm.Attempts.Buckets = []contract.AttemptBucket{{Account: pick("a"), Model: pick("m"), FirstAt: start, LastAt: start, Count: 2}}
			sm.Attempts.Triggers = []contract.TriggerRef{{Seq: 3, Account: pick("a"), Model: pick("m")}}
			sm.Skips.Buckets = []contract.SkipBucket{{Account: pick("a"), Reason: contract.SkipCooling, Cause: pick("c"), UntilMin: start, UntilMax: start}}
			sm.Waits.Buckets = []contract.WaitBucket{{Stage: contract.WaitQuotaRestore, Account: pick("a"), FirstAt: start, LastAt: start, MaxNS: 5}, {Stage: contract.WaitRound, Account: pick("a")}}
			sm.Attempts.Slowest = []contract.SlowCandidate{{Seq: 2, Account: pick("a"), Model: pick("m"), Start: start, FirstEventNS: 7}}
			sm.Attempts.Watchdog = []contract.SlowCandidate{{Seq: 4, Account: pick("a"), Model: pick("m"), Start: start}}
		}
		switch next(10) {
		case 0:
			c.CacheHit = true
		case 1:
			s.Record.DirectKey = true
		case 2:
			s.UnknownVersion = true
		}
		rows = append(rows, s)
	}
	return rows
}

func TestPoolProjectKeepsEveryItemAndDropsOnlyTwoKinds(t *testing.T) {
	rows := poolSyntheticRows(600, 3)
	f, err := project(rows)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := project(rows)
	if !reflect.DeepEqual(f, again) {
		t.Fatal("the projection is not a pure function of its rows")
	}
	var kept []*ledgerapi.Summary
	var attempts, skips, waits, exts int
	for i := range rows {
		s := &rows[i]
		c := s.Record.Call
		quota := 0
		for _, w := range c.Waits {
			if w.Stage == contract.WaitQuotaRestore {
				quota++
			}
		}
		items := len(c.Attempts) + len(c.Skips) + quota
		if c.Summaries != nil {
			items++
		}
		if c.CacheHit || s.Record.DirectKey || (items == 0 && !s.UnknownVersion) {
			continue
		}
		kept = append(kept, s)
		attempts, skips, waits = attempts+len(c.Attempts), skips+len(c.Skips), waits+quota
		if c.Summaries != nil {
			exts += 6
		}
	}
	if len(f.rows) != len(kept) || len(f.attempts) != attempts || len(f.skips) != skips || len(f.waits) != waits || len(f.exts) != exts {
		t.Fatalf("rows %d/%d attempts %d/%d skips %d/%d waits %d/%d exts %d/%d", len(f.rows), len(kept), len(f.attempts), attempts, len(f.skips), skips, len(f.waits), waits, len(f.exts), exts)
	}
	var a0 uint32
	for i, s := range kept {
		r := &f.rows[i]
		if string(f.ids[r.idStart:r.idStart+uint32(r.idLen)]) != s.Record.CallID || r.at != s.Record.At.UnixNano() || f.strs[r.project] != s.Record.Call.Project || f.strs[r.policy] != s.Record.Call.Policy {
			t.Fatalf("row %d does not carry its call", i)
		}
		for k, a := range f.attempts[a0:r.attemptEnd] {
			want := s.Record.Call.Attempts[k]
			if f.strs[a.account] != want.Account || f.strs[a.model] != want.Model || a.start != want.Start.UnixNano() || a.firstEvent != int64(want.FirstEvent) {
				t.Fatalf("row %d attempt %d differs", i, k)
			}
		}
		a0 = r.attemptEnd
	}
}

func TestPoolProjectOverflowKeepsPackingAndFailsDerivation(t *testing.T) {
	row := poolSyntheticRows(1, 1)[0]
	row.Record.Call.CacheHit, row.Record.DirectKey, row.UnknownVersion = false, false, false
	row.Record.Call.Attempts, row.Record.CallID = nil, "overflow-call"
	for i := range 66000 {
		row.Record.Call.Attempts = append(row.Record.Call.Attempts, contract.AttemptRecord{Seq: i + 1, Account: fmt.Sprintf("acct-%d", i)})
	}
	if _, err := project([]ledgerapi.Summary{row}); err == nil {
		t.Fatal("a string table past 65535 entries must fail the projection")
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	b, err := pack([]ledgerapi.Summary{row})
	if err != nil || b == nil || b.facts != nil || b.count != 1 {
		t.Fatalf("pack: %v %+v", err, b)
	}
	if text := logs.String(); strings.Count(text, "level=WARN") != 1 || !strings.Contains(text, "without event projection") || !strings.Contains(text, "rows=1") || strings.Contains(text, "acct-") || strings.Contains(text, "overflow-call") {
		t.Fatalf("log %q", text)
	}
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
	f.tweak = func(v *snapshot) { v.blocks = append(v.blocks, b) }
	s := &store{cfg: config{RetentionDays: 30}}
	if _, err := s.deriveMembership(t.Context(), f.poolSnap(), f.poolQctx()); err == nil || !poolIsInternal(err) || s.maintenanceFailures != 0 {
		t.Fatalf("overflow: %v maintenance %d", err, s.maintenanceFailures)
	}
	f.tweak = func(v *snapshot) { v.blocks = append(v.blocks, &block{count: 1}) }
	if _, err := s.deriveMembership(t.Context(), f.poolSnap(), f.poolQctx()); err == nil || !poolIsInternal(err) || s.maintenanceFailures != 0 {
		t.Fatalf("hand-made block: %v maintenance %d", err, s.maintenanceFailures)
	}
}

func poolIsInternal(err error) bool { return errors.Is(err, errPoolInternal) }

func TestPoolDerivationNeverDecodesTheSummaries(t *testing.T) {
	f := poolQuotaFix(t)
	for i := range 40 {
		f.poolCall(fmt.Sprintf("x%d", i), 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	}
	f.chunk = 16
	f.tweak = func(v *snapshot) {
		for _, b := range v.blocks {
			b.data = []byte("not a compressed block")
		}
	}
	v := f.poolViewOf()
	if e := v.poolOne(t); e.AffectedCalls != 40 {
		t.Fatalf("affected %d", e.AffectedCalls)
	}
}

func TestPoolProjectionIsTheSameForEveryRoute(t *testing.T) {
	f := poolQuotaFix(t)
	for i := range 1100 {
		f.poolCall(fmt.Sprintf("x%04d", i), 20*poolMin+time.Duration(i)*time.Millisecond, 25*poolMin+time.Duration(i)*time.Millisecond, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	}
	members := func(snap *snapshot) string {
		mem, err := eventMembership(t.Context(), snap, f.poolQctx(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for key, refs := range mem.calls() {
			out = append(out, fmt.Sprint(key.callID, refs))
		}
		slices.Sort(out)
		return fmt.Sprint(len(mem.events), out)
	}
	tail := f.poolSnap()
	f.chunk = 512
	online := f.poolSnap()
	history := newIndexState(config{IndexMaxCalls: 1 << 20}, map[string]dayState{})
	history.tail = slices.Clone(f.rows)
	x := newIndexState(config{IndexMaxCalls: 1 << 20}, map[string]dayState{})
	if err := x.install(&item{history: history, dates: map[string]dayState{}}); err != nil {
		t.Fatal(err)
	}
	installed := f.poolSnap()
	installed.blocks, installed.tail = x.blocks, x.tail
	want := members(tail)
	if got := members(online); got != want {
		t.Fatal("online packing derives a different result")
	}
	if got := members(installed); got != want || len(x.blocks) != 1 {
		t.Fatalf("installed history derives a different result (%d blocks)", len(x.blocks))
	}
}

func TestPoolTrimmedAndDeletedRowsDoNotParticipate(t *testing.T) {
	f := poolQuotaFix(t)
	for i := range 1100 {
		f.poolCall(fmt.Sprintf("x%04d", i), 20*poolMin, 25*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
		f.rows[i].Day = "2020-01-01"
	}
	f.chunk = 512
	count := func(mut func(*snapshot)) int {
		f.tweak = mut
		return f.poolViewOf().poolOne(t).AffectedCalls
	}
	if got := count(nil); got != 1100 {
		t.Fatalf("baseline %d", got)
	}
	if got := count(func(v *snapshot) { v.blocks = v.blocks[1:] }); got != 588 {
		t.Fatalf("after dropping a block %d", got)
	}
	if got := count(func(v *snapshot) {
		state := v.days["2020-01-01"]
		state.first = 1000
		v.days["2020-01-01"] = state
	}); got != 1100-99 {
		t.Fatalf("after deleting the head of the day %d", got)
	}
}
