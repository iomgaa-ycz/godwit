package budgets

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const spendRule = `{"id": "spend", "metric": "list_cost", "cap": 1000, "cycle": "month"}`

func TestNothingIsWrittenBeforeTheCommit(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	prepared, err := w.rt.Prepare(w.config(rules(spendRule)))
	must(t, err)
	state := stateOf(t, prepared.Set())
	canonical, err := filepath.EvalSymlinks(w.dir)
	must(t, err)
	if state.Dir() != canonical || state.DirCurrency() != "" || len(state.ConfigRules()) != 1 || state.ConfigRules()[0].ID != "spend" {
		t.Errorf("directory %q, currency %q, rules %+v", state.Dir(), state.DirCurrency(), state.ConfigRules())
	}
	must(t, prepared.Discard())
	w.abandoned()
	if got := files(t, w.dir); len(got) != 1 || got["budgets.lock"] != "" {
		t.Errorf("files after a refused start = %v", got)
	}
	for _, meta := range []string{`{`, `{"version": 2, "currency": "USD"}`, `{"version": 1, "currency": "usd"}`, `{"version": 1, "currency": "USD", "more": 1}`} {
		w.write(metaFile, meta)
		must(t, w.rt.Reconcile(w.config("")))
		if err := w.rt.CheckActive(w.config("")); err == nil || !strings.Contains(err.Error(), metaFile) {
			t.Errorf("%s: %v", meta, err)
		}
		if got := files(t, w.dir); len(got) != 2 || got[metaFile] != meta {
			t.Errorf("files = %v", got)
		}
	}
	missing := newWorld(t, filepath.Join(w.dir, "missing"), epoch)
	must(t, missing.rt.Reconcile(missing.config("")))
	if err := missing.rt.CheckActive(missing.config("")); err == nil || !strings.Contains(err.Error(), "budgets.dir") {
		t.Errorf("a missing directory: %v", err)
	}
}

func TestTheFirstAmountLocksTheCurrency(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	set := func(currency string) {
		w.host.change(func(h *budgetstest.FakeHost) {
			h.Currency, h.Prices = currency, budgetstest.Prices{"up-big": price(1, 1)}
			if currency == "" {
				h.Prices = nil
			}
		})
	}
	meta := func(want string) {
		t.Helper()
		if got := files(t, w.dir)[metaFile]; got != `{"version":1,"currency":"`+want+"\"}\n" || w.state().DirCurrency() != want {
			t.Errorf("meta = %q, currency %q, want %q", got, w.state().DirCurrency(), want)
		}
	}
	set("")
	w.load("")
	w.begin(caller{}).try("up-big", tokens(1, 1), -1, "").end(contract.OutcomeSuccess)
	if _, there := files(t, w.dir)[metaFile]; there {
		t.Error("meta.json is written before the first line")
	}
	w.flush()
	meta("")
	set("EUR")
	w.load(rules(spendRule))
	if r := w.rule("spend"); r.CapCurrency != "EUR" || r.Problem != "" {
		t.Errorf("before the lock = %+v", r)
	}
	w.begin(caller{}).try("up-big", tokens(1, 1), 40, "EUR").end(contract.OutcomeSuccess)
	meta("")
	w.flush()
	meta("EUR")
	w.expect("spend", 40, 0, 1, 0)
	set("CNY")
	if r := w.rule("spend"); r.CapCurrency != "EUR" || r.Problem != budgetsapi.ProblemCurrencyChanged || r.Used != 40 {
		t.Errorf("after a change = %+v", r)
	}
	w = w.restarted()
	w.load(rules(spendRule))
	meta("EUR")
	w.expect("spend", 40, 0, 1, 0)

	w = newWorld(t, t.TempDir(), epoch)
	w.load("")
	r := w.begin(caller{}).try("up-big", tokens(1, 1), 40, "JPY")
	set("")
	w.flush()
	r.end(contract.OutcomeSuccess)
	meta("JPY")

	w = newWorld(t, "", epoch)
	w.load(rules(spendRule))
	w.begin(caller{}).try("up-big", tokens(1, 1), -1, "").end(contract.OutcomeSuccess)
	if got := w.state().DirCurrency(); got != "" {
		t.Errorf("memory is locked to %q too early", got)
	}
	w.spend(caller{}, 1, 1, 3)
	set("CNY")
	if got := w.state().DirCurrency(); got != "USD" || w.rule("spend").Problem != budgetsapi.ProblemCurrencyChanged {
		t.Errorf("memory is locked to %q, %+v", got, w.rule("spend"))
	}
}

func TestTheLinesHoldWhatCountsAndNothingElse(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("t", "tokens", 1<<40, "day"), stored("c", "list_cost", 1<<40, "day"))
	w.load("")
	usage := contract.Usage{"input_tokens": {Value: 10}, "output_tokens": {Value: 2}, "cache_read_tokens": {Value: 30}, "cache_write_tokens": {Value: 8}, "cache_write_1h_tokens": {Value: 4}}
	w.begin(caller{key: "child", project: "paper"}).try("up-big", usage, 77, "USD").end(contract.OutcomeSuccess)
	w.begin(caller{input: 100, model: "BIG"}).end(contract.OutcomeSuccess)
	w.flush()
	const at = `"process_start":"2031-03-05T11:59:00Z","call_id":"call-%d",%s"at":"2031-03-05T12:00:00Z",`
	want := `{"version":1,"type":"attempt",` + fmt.Sprintf(at, 1, `"seq":1,`) + `"project":"paper","key_id":"child","parent_key_id":"key","user_id":"usr","model":"big","direct_key":false,` +
		`"usage":{"input_tokens":10,"output_tokens":2,"cache_read_tokens":30,"cache_write_tokens":8,"cache_write_1h_tokens":4},"standard_tokens":36,"list_cost_micros":77,"currency":"USD"}` + "\n" +
		`{"version":1,"type":"request",` + fmt.Sprintf(at, 1, "") + `"project":"paper","key_id":"child","parent_key_id":"key","user_id":"usr","model":"big","direct_key":false,"standard_tokens":0,"list_cost_micros":null,"currency":""}` + "\n" +
		`{"version":1,"type":"request",` + fmt.Sprintf(at, 2, "") + `"project":"","key_id":"","parent_key_id":"","user_id":"","model":"BIG","direct_key":false,"estimated":true,"standard_tokens":5220,"list_cost_micros":null,"currency":"",` +
		`"charges":[{"budget":"bud_t","metric":"tokens","amount":5220}]}` + "\n"
	if got := files(t, w.dir)["count-2031-03-05.jsonl"]; got != want {
		t.Errorf("lines = %s\nwant %s", got, want)
	}
	w.snapshot()
	for name, text := range files(t, w.dir) {
		info, err := os.Stat(filepath.Join(w.dir, name))
		must(t, err)
		if info.Mode().Perm() != 0o600 && name != "budgets.lock" {
			t.Errorf("%s has mode %v", name, info.Mode())
		}
		for _, secret := range []string{accountName, "up-big", fmt.Sprint(actualCost)} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %q", name, secret)
			}
		}
	}
}

func TestTwoHundredFiftySixLinesAreWrittenAtOnce(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.load("")
	for range flushLines / 2 {
		w.spend(caller{}, 1, 1, 1)
	}
	eventually(t, "the batch is on disk", func() bool {
		return strings.Count(files(t, w.dir)["count-2031-03-05.jsonl"], "\n") == flushLines
	})
}

func (w *world) onSync(hook func() error) {
	if hook == nil {
		w.sync.Store(nil)
		return
	}
	w.sync.Store(&hook)
}

func TestABlockedDiskHoldsNobodyUp(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("r", "requests", 1<<40, "day"))
	w.load("")
	entered, open := make(chan struct{}), make(chan struct{})
	w.onSync(func() error { entered <- struct{}{}; <-open; return nil })
	w.spend(caller{}, 1, 1, 1)
	w.tick <- time.Time{}
	<-entered
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range queueLines / 2 {
			w.spend(caller{}, 1, 1, 1)
		}
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("calls wait for the disk")
	}
	w.expect("bud_r", 1+queueLines/2, 0, 0, 0)
	if log := w.view().CountLog; log.WriteErrors != 2 || log.FailingSince.IsZero() {
		t.Errorf("with a full queue = %+v", log)
	}
	open <- struct{}{}
	<-entered
	if log := w.view().CountLog; log.FailingSince.IsZero() {
		t.Error("the log counts as healthy before the queue is written")
	}
	w.onSync(nil)
	open <- struct{}{}
	w.flush()
	if got := strings.Count(files(t, w.dir)["count-2031-03-05.jsonl"], "\n"); got != queueLines || !w.view().CountLog.FailingSince.IsZero() {
		t.Errorf("%d lines are on disk, %+v", got, w.view().CountLog)
	}
}

func TestADayRemovedByHandDoesNotStopTheLog(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.load("")
	w.spend(caller{}, 1, 1, 1)
	w.flush()
	w.onSync(func() error { return errors.New("the disk is broken") })
	w.spend(caller{}, 1, 1, 1)
	w.flush()
	eventually(t, "both tries failed", func() bool { return w.view().CountLog.WriteErrors == 2 })
	must(t, os.Remove(filepath.Join(w.dir, "count-2031-03-05.jsonl")))
	w.onSync(nil)
	w.flush()
	if log := w.view().CountLog; !log.FailingSince.IsZero() {
		t.Errorf("count log = %+v", log)
	}
	w = w.restarted()
	w.store(stored("r", "requests", 9, "day"))
	w.load("")
	w.expect("bud_r", 1, 0, 0, 0)
}

func TestAFullQueueDropsNewLines(t *testing.T) {
	const produced, tries = 100_000, 3
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("t", "tokens", 1<<40, "month"))
	w.load("")
	w.onSync(func() error { return errors.New("the disk is broken") })
	set, release := w.rt.Acquire()
	r := w.begin(caller{})
	record := func(n int) {
		for range n {
			r.seq++
			must(t, set.Meter()[0].Impl.Record(t.Context(), r.call, &contract.Attempt{Seq: r.seq}, tokens(1, 0)))
		}
	}
	record(1)
	w.tick <- time.Time{}
	since := w.env.now()
	for range tries - 1 {
		w.tick <- time.Time{}
	}
	eventually(t, "every try failed", func() bool { return w.view().CountLog.WriteErrors == tries })
	w.advance(time.Minute)
	record(produced - 1)
	log := w.view().CountLog
	if want := uint64(tries + produced - queueLines); log.WriteErrors != want || !log.FailingSince.Equal(since) || !log.LastErrorAt.Equal(since.Add(time.Minute)) || log.Storage != "file" {
		t.Errorf("count log = %+v, want %d errors since %s", log, want, since)
	}
	w.expect("bud_t", produced, 0, 0, 0)
	w.onSync(nil)
	w.flush()
	if got := strings.Count(files(t, w.dir)["count-2031-03-05.jsonl"], "\n"); got != queueLines {
		t.Errorf("%d lines are on disk", got)
	}
	if log := w.view().CountLog; !log.FailingSince.IsZero() || log.LastErrorAt.IsZero() {
		t.Errorf("after the recovery = %+v", log)
	}
	r.end(contract.OutcomeCanceled)
	release()
	w.flush()
	w = w.restarted()
	w.store(stored("t", "tokens", 1<<40, "month"), stored("later", "tokens", 1<<40, "month"))
	w.load("")
	w.expect("bud_t", produced, 0, 0, 0)
	w.expect("bud_later", queueLines, 0, 0, 0)
}

func TestRecoveryRightBeforeShutdownKeepsOverflowedCount(t *testing.T) {
	const produced = 100_001
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("t", "tokens", 1<<40, "month"))
	w.load("")
	w.onSync(func() error { return errors.New("the disk is broken") })
	set, release := w.rt.Acquire()
	r := w.begin(caller{})
	record := func(from, to int) {
		for i := from; i < to; i++ {
			must(t, set.Meter()[0].Impl.Record(t.Context(), r.call, &contract.Attempt{Seq: i + 1}, tokens(1, 0)))
		}
	}
	record(0, 1)
	w.tick <- time.Time{}
	eventually(t, "the failing turn is over", func() bool { return w.view().CountLog.WriteErrors == 1 })
	record(1, produced)
	r.end(contract.OutcomeCanceled)
	release()
	w.onSync(nil)
	w = w.restarted()
	w.load("")
	w.expect("bud_t", produced, 0, 0, 0)
}

func TestInvalidUTF8DoesNotStallTheLog(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("r", "requests", 100, "day"))
	w.load(`, "on_write_error": "deny"`)
	w.spend(caller{model: "bad\xff", project: "bad\xc3(", key: "k\xff"}, 1, 1, 1)
	w.flush()
	if log := w.view().CountLog; log.WriteErrors != 0 || !log.FailingSince.IsZero() {
		t.Fatalf("invalid UTF-8 stalled count log: %+v", log)
	}
	w = w.restarted()
	must(t, os.Remove(filepath.Join(w.dir, snapshotFile)))
	w.load(`, "on_write_error": "deny"`)
	w.expect("bud_r", 1, 0, 0, 0)
}

func TestTheChosenAnswerToAFailingLog(t *testing.T) {
	for _, policy := range []string{"degrade", "deny"} {
		w := newWorld(t, t.TempDir(), epoch)
		hard, shadow := stored("hard", "requests", 100, "day"), stored("shadow", "requests", 100, "day")
		hard.ModelPattern, shadow.ModelPattern, shadow.Enforce = "big", "small", false
		w.store(hard, shadow)
		w.load(`, "on_write_error": "` + policy + `"`)
		broken := map[bool]func() error{true: func() error { panic("the disk is broken") }, false: func() error { return errors.New("the disk is broken") }}
		for _, hook := range broken {
			w.onSync(hook)
			w.spend(caller{model: "big"}, 1, 1, 1)
			w.flush()
			if r := w.begin(caller{model: "big"}); policy == "deny" {
				r.refused(t, 503, "budget_log_unwritable", "the budget log cannot be written", 0)
			} else if !r.admitted() {
				t.Errorf("degrade refuses: %+v", r.verdict)
			} else {
				r.end(contract.OutcomeCanceled)
			}
			for _, model := range []string{"small", "other"} {
				if r := w.begin(caller{model: model}); !r.admitted() {
					t.Errorf("%s refuses %s: %+v", policy, model, r.verdict)
				} else {
					r.end(contract.OutcomeCanceled)
				}
			}
			w.onSync(nil)
			w.flush()
			w.spend(caller{model: "big"}, 1, 1, 1)
			w.flush()
		}
		text := files(t, w.dir)["count-2031-03-05.jsonl"]
		if strings.Count(text, "\n") != 8 {
			t.Errorf("a failed batch is lost or written twice:\n%s", text)
		}
		w.expect("bud_hard", 4, 0, 0, 0)
	}
}

func TestAFullQueueRefusesOnlyWhatThePolicyNames(t *testing.T) {
	for _, policy := range []string{"degrade", "deny"} {
		w := newWorld(t, t.TempDir(), epoch)
		counted := stored("counted", "requests", 1<<40, "month")
		counted.ModelPattern = "big"
		w.store(counted)
		w.load(`, "on_write_error": "` + policy + `"`)
		w.onSync(func() error { return errors.New("the disk is full") })
		w.spend(caller{model: "big"}, 1, 1, 1)
		w.flush()
		for range queueLines / 2 {
			w.spend(caller{model: "small"}, 1, 1, 1)
		}
		p, _ := w.state().(*instance)
		p.domain.mu.Lock()
		waiting := len(p.domain.pending)
		p.domain.mu.Unlock()
		if waiting != queueLines {
			t.Errorf("%s: %d lines wait, want %d", policy, waiting, queueLines)
		}
		if r := w.begin(caller{model: "big"}); policy == "deny" {
			r.refused(t, 503, "budget_log_unwritable", "the budget log cannot be written", 0)
		} else {
			r.try("up-big", tokens(1, 1), 1, "USD").end(contract.OutcomeSuccess)
		}
		want := map[string]int64{"degrade": 2, "deny": 1}[policy]
		w.expect("bud_counted", want, 0, 0, 0)
		w.onSync(nil)
		w.flush()
		if got := strings.Count(files(t, w.dir)["count-2031-03-05.jsonl"], "\n"); got != queueLines {
			t.Errorf("%s: %d lines are on disk", policy, got)
		}
		w.spend(caller{model: "big"}, 1, 1, 1)
		w.expect("bud_counted", want+1, 0, 0, 0)
	}
}

func TestExpiredDaysAreRemoved(t *testing.T) {
	w := newWorld(t, t.TempDir(), time.Date(2031, 3, 5, 23, 59, 0, 0, time.UTC))
	for day := time.Date(2031, 1, 20, 0, 0, 0, 0, time.UTC); day.Before(epoch.AddDate(0, 0, -1)); day = day.AddDate(0, 0, 1) {
		w.write("count-"+day.Format(time.DateOnly)+".jsonl", "{}\n")
	}
	for _, other := range []string{"count-2031-1-1.jsonl", "count-2031-01-20.txt", "2031-01-20.jsonl"} {
		w.write(other, "kept")
	}
	days := func() (first string, n int) {
		names := slices.DeleteFunc(slices.Sorted(maps.Keys(files(t, w.dir))), func(name string) bool { return len(name) != len("count-2031-01-20.jsonl") })
		return names[0], len(names)
	}
	w.load(`, "retention_days": 32`)
	w.spend(caller{}, 1, 1, 1)
	w.flush()
	if first, n := days(); first != "count-2031-02-01.jsonl" || n != 33 {
		t.Errorf("before midnight %d days are kept, from %s", n, first)
	}
	w.advance(2 * time.Minute)
	w.spend(caller{}, 1, 1, 1)
	w.flush()
	if first, n := days(); first != "count-2031-02-02.jsonl" || n != 33 {
		t.Errorf("after midnight %d days are kept, from %s", n, first)
	}
	if got := files(t, w.dir); got["count-2031-1-1.jsonl"] != "kept" || got["count-2031-01-20.txt"] != "kept" || got["2031-01-20.jsonl"] != "kept" {
		t.Error("a file of another kind is removed")
	}
}

func TestASnapshotIsWrittenAfterAChange(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	shadow := stored("shadow", "requests", 0, "day")
	shadow.Enforce = false
	w.store(shadow)
	w.load("")
	last := ""
	for i, tc := range []struct {
		change func()
		want   bool
	}{
		{func() {}, true},
		{func() {}, false},
		{func() { w.begin(caller{}).end(contract.OutcomeCanceled) }, true},
		{func() {}, false},
		{func() { w.spend(caller{}, 1, 1, 1) }, true},
		{func() {}, false},
	} {
		w.advance(time.Minute)
		tc.change()
		w.snapshot()
		if now := files(t, w.dir)[snapshotFile]; (now != last) != tc.want {
			t.Errorf("step %d: snapshot = %s", i, now)
		} else {
			last = now
		}
	}
}

func TestAFailedSnapshotOrCleanupIsCountedButRefusesNothing(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	for _, name := range []string{snapshotFile, "count-2031-01-01.jsonl"} {
		must(t, os.Mkdir(filepath.Join(w.dir, name), 0o700))
		must(t, os.WriteFile(filepath.Join(w.dir, name, "inside"), nil, 0o600))
	}
	broken := stored("broken", "requests", 0, "day")
	broken.ModelPattern = "re:("
	w.store(stored("r", "requests", 9, "day"), broken)
	w.load(`, "retention_days": 32, "on_write_error": "deny"`)
	w.spend(caller{}, 1, 1, 1)
	w.snapshot()
	if log := w.view().CountLog; log.WriteErrors != 1 || log.LastErrorAt.IsZero() || !log.FailingSince.IsZero() {
		t.Errorf("after a failed snapshot = %+v", log)
	}
	must(t, os.RemoveAll(filepath.Join(w.dir, snapshotFile)))
	w.snapshot()
	if log := w.view().CountLog; log.WriteErrors != 2 || !log.FailingSince.IsZero() {
		t.Errorf("after a failed cleanup = %+v", log)
	}
	w.spend(caller{}, 1, 1, 1)
	if n := len(w.view().Rules); n != 1 || !strings.Contains(w.log.String(), "a stored budget cannot be read") {
		t.Errorf("%d budgets count", n)
	}
}

func TestAMonthIsCompleteOnItsLastDay(t *testing.T) {
	w := newWorld(t, t.TempDir(), moment(t, "2031-02-28T15:59:59Z"))
	const zone = `, "timezone": "Asia/Shanghai", "retention_days": 32`
	w.load(zone)
	w.spend(caller{}, 1000, 0, 1)
	w.advance(time.Second)
	w.spend(caller{}, 1, 0, 1)
	for range 31 {
		w.flush()
		w.snapshot()
		w.advance(23*time.Hour + 59*time.Minute)
		w.spend(caller{}, 1, 0, 1)
	}
	w.flush()
	w.store(stored("m", "tokens", 1<<40, "month"))
	w.counted()
	if r := w.rule("bud_m"); !r.CycleStart.Equal(moment(t, "2031-02-28T16:00:00Z")) || r.Used != 32 {
		t.Errorf("on the last day = %+v", r)
	}
}
