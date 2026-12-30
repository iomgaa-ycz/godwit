package budgets

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type writtenLine struct {
	Type      string    `json:"type"`
	Start     string    `json:"process_start"`
	Call      string    `json:"call_id"`
	Seq       int       `json:"seq"`
	At        time.Time `json:"at"`
	Project   string    `json:"project"`
	Key       string    `json:"key_id"`
	Parent    string    `json:"parent_key_id"`
	User      string    `json:"user_id"`
	Model     string    `json:"model"`
	Direct    bool      `json:"direct_key"`
	Estimated bool      `json:"estimated"`
	Tokens    int64     `json:"standard_tokens"`
	Cost      *int64    `json:"list_cost_micros"`
	Currency  string    `json:"currency"`
	Charges   []struct {
		Budget string `json:"budget"`
		Amount int64  `json:"amount"`
	} `json:"charges"`
}

func readAll(t *testing.T, dir string) []writtenLine {
	t.Helper()
	var out []writtenLine
	seen := map[string]bool{}
	texts := files(t, dir)
	for _, name := range slices.Sorted(maps.Keys(texts)) {
		if !strings.HasPrefix(name, "count-") {
			continue
		}
		for raw := range strings.SplitSeq(texts[name], "\n") {
			var line writtenLine
			if json.Unmarshal([]byte(raw), &line) != nil {
				continue
			}
			key := fmt.Sprint(line.Start, line.Call, line.Type, line.Seq)
			if !seen[key] {
				out = append(out, line)
			}
			seen[key] = true
		}
	}
	return out
}

func sumFor(lines []writtenLine, r budgetsapi.RuleState, covers func(writtenLine) bool) (used, estimated, unpriced int64) {
	for _, line := range lines {
		if !covers(line) || line.At.Before(r.CountedSince) || (r.Metric == "list_cost" && line.Direct) {
			continue
		}
		var amount int64
		switch {
		case r.Metric == "requests":
			if line.Type == "request" {
				used++
			}
			continue
		case line.Type == "request" && !line.Estimated:
			continue
		case r.Metric == "tokens":
			amount = line.Tokens
		case line.Cost == nil || line.Currency != r.CapCurrency:
			unpriced++
			continue
		default:
			amount = *line.Cost
		}
		for _, c := range line.Charges {
			if c.Budget == r.ID {
				amount = c.Amount
			}
		}
		used += amount
		if line.Estimated {
			estimated += amount
		}
	}
	return used, estimated, unpriced
}

func (w *world) agrees(covers map[string]func(writtenLine) bool, when string) {
	w.t.Helper()
	lines := readAll(w.t, w.dir)
	for _, r := range w.view().Rules {
		used, estimated, unpriced := sumFor(lines, r, covers[r.ID])
		if r.Used != used || r.Estimated != estimated || r.UnpricedAttempts != unpriced {
			w.t.Fatalf("%s: %s counts %d, %d, %d; the lines since %s give %d, %d, %d", when, r.ID, r.Used, r.Estimated, r.UnpricedAttempts, r.CountedSince, used, estimated, unpriced)
		}
	}
}

func everyLine(writtenLine) bool { return true }

type dice uint64

func (d *dice) IntN(n int) int {
	*d = *d*6364136223846793005 + 1442695040888963407
	return int(*d>>33) % n
}

func TestEveryRestartGivesTheSumOfTheLines(t *testing.T) {
	random := dice(24)
	user := stored("user", "list_cost", 1<<50, "week")
	user.UserID = "usr"
	model := stored("model", "requests", 1<<50, "month")
	model.ModelPattern = "big"
	paper := stored("paper", "tokens", 1<<50, "hours")
	paper.Project, paper.CycleHours = "paper", 7
	parent := stored("parent", "list_cost", 1<<50, "total")
	parent.KeyID = "key"
	shadow := stored("shadow", "requests", 0, "day")
	shadow.Enforce = false
	covers := map[string]func(writtenLine) bool{
		"bud_user": func(l writtenLine) bool { return l.User == "usr" }, "bud_model": func(l writtenLine) bool { return strings.EqualFold(l.Model, "big") },
		"bud_paper": func(l writtenLine) bool { return l.Project == "paper" }, "bud_parent": func(l writtenLine) bool { return l.Key == "key" || l.Parent == "key" },
		"bud_shadow": everyLine, "tokens-total": everyLine,
	}
	config := `, "timezone": "America/New_York"` + rules(written("tokens-total", "tokens", "9007199254740991", "total"))
	w := newWorld(t, t.TempDir(), epoch)
	w.store(user, model, paper, parent, shadow)
	w.load(config)
	var began time.Time
	endings := []contract.OutcomeKind{contract.OutcomeSuccess, contract.OutcomeSuccess, contract.OutcomeExhausted}
	step := func() {
		w.advance(time.Duration(random.IntN(int(2 * time.Hour))))
		r := w.begin(caller{
			key: []string{"key", "child", "other", ""}[random.IntN(4)], project: []string{"paper", ""}[random.IntN(2)],
			model: []string{"big", "BIG", "small"}[random.IntN(3)], input: float64(random.IntN(5000)), direct: random.IntN(5) == 0,
		})
		for range random.IntN(3) {
			r.try([]string{"up-big", "up-small"}[random.IntN(2)], tokens(float64(random.IntN(3000)), float64(1+random.IntN(900))), int64(random.IntN(9000))-1000, "USD")
		}
		r.end(endings[random.IntN(3)])
	}
	for round := range 28 {
		for range 5 + random.IntN(10) {
			step()
			if random.IntN(4) == 0 {
				w.flush()
			}
		}
		if random.IntN(3) == 0 {
			w.snapshot()
			step()
		}
		w.flush()
		shadowed := w.rule("bud_shadow").WouldRejectCalls
		day := "count-" + w.env.now().UTC().Format(time.DateOnly) + ".jsonl"
		how := []string{"stop", "stop with a running call", "kill", "damaged snapshot", "no snapshot", "torn line", "repeated lines"}[round%7]
		switch how {
		case "stop":
			w = w.restarted()
		case "stop with a running call":
			r := w.begin(caller{input: 9}).try("up-big", tokens(5, 5), 5, "USD")
			w.flush()
			next := w.killed()
			r.end(contract.OutcomeCanceled)
			w = next
		default:
			w = w.killed()
			text := files(t, w.dir)[day]
			switch how {
			case "damaged snapshot":
				w.write(snapshotFile, `{"version": 1, "budgets": [`)
			case "torn line":
				w.write(day, text+`{"version":1,"type":"request","call_id":"torn`)
			case "no snapshot":
				must(t, os.RemoveAll(filepath.Join(w.dir, snapshotFile)))
			case "repeated lines":
				must(t, os.RemoveAll(filepath.Join(w.dir, snapshotFile)))
				w.write(day, text+text)
			}
		}
		w.load(config)
		w.agrees(covers, how)
		step()
		w.flush()
		w.agrees(covers, "after "+how)
		total := w.rule("tokens-total")
		if began.IsZero() {
			began = epoch.Add(-time.Minute)
		}
		if how == "stop" && w.rule("bud_shadow").WouldRejectCalls < min(shadowed, 1) && w.rule("bud_shadow").CycleStart.Before(w.env.now().Add(-2*time.Hour)) {
			t.Errorf("a clean stop lost the %d calls that would be refused", shadowed)
		}
		if slices.Contains([]string{"damaged snapshot", "no snapshot", "repeated lines"}, how) {
			began = readAll(t, w.dir)[0].At
		}
		if !total.CycleStart.Equal(began) {
			t.Fatalf("%s: the total starts at %s, want %s", how, total.CycleStart, began)
		}
		w.nothingReserved()
	}
}

func scans(w *world) int { return strings.Count(w.log.String(), "were counted from the count log") }

func TestBackfillNeitherMissesNorRepeatsConcurrentCalls(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	covers := map[string]func(writtenLine) bool{}
	w.load("")
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			for range 150 {
				w.spend(caller{project: fmt.Sprint(i % 2), input: 3}, 5, 1, 2)
			}
		})
	}
	stopTicks := make(chan struct{})
	var ticks sync.WaitGroup
	ticks.Go(func() {
		for {
			select {
			case w.tick <- time.Time{}:
			case <-stopTicks:
				return
			}
		}
	})
	var list []budgetsapi.Rule
	before := scans(w)
	for i := range 40 {
		r := stored(fmt.Sprint(i), []string{"tokens", "requests", "list_cost"}[i%3], 1<<50, "day")
		covers[r.ID] = everyLine
		if i%4 == 0 {
			r.Project = "1"
			covers[r.ID] = func(l writtenLine) bool { return l.Project == "1" }
		}
		list = append(list, r)
		w.store(list...)
		if r := w.begin(caller{}); !r.admitted() {
			t.Error("a call waits for the backfill")
		} else {
			r.end(contract.OutcomeCanceled)
		}
	}
	group.Wait()
	close(stopTicks)
	ticks.Wait()
	w.counted()
	w.flush()
	w.agrees(covers, "after the backfill")
	w.expect("bud_1", 1200, 0, 0, 0)
	w.expect("bud_0", 600*10, 0, 0, 0)
	if n := scans(w) - before; n > 40 {
		t.Errorf("%d scans for 40 budgets", n)
	}
	before = scans(w)
	for i := range 100 {
		list = append(list, stored(fmt.Sprint("more-", i), "requests", 1<<50, "week"))
	}
	w.store(list...)
	w.counted()
	if n := scans(w) - before; n != 1 {
		t.Errorf("%d scans for 100 budgets written at once", n)
	}
	w.expect("bud_more-99", 1200, 0, 0, 0)
}

func TestTheTurnOfACycleReadsNothing(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("d", "tokens", 1<<40, "day"), stored("r", "tokens", 1<<40, "day"))
	w.load("")
	w.spend(caller{}, 10, 0, 1)
	w.advance(time.Second)
	w.reset("bud_r")
	w.counted()
	w.expect("bud_r", 0, 0, 0, 0)
	w.spend(caller{}, 5, 0, 1)
	before := scans(w)
	for range 3 {
		w.advance(24 * time.Hour)
		w.counted()
		w.expect("bud_d", 0, 0, 0, 0)
		w.expect("bud_r", 0, 0, 0, 0)
		w.spend(caller{}, 7, 0, 1)
		w.expect("bud_r", 7, 0, 0, 0)
	}
	if r := w.rule("bud_r"); !r.CountedSince.Equal(r.CycleStart) {
		t.Errorf("an old reset still counts: %+v", r)
	}
	if n := scans(w) - before; n != 0 {
		t.Errorf("the turn of a cycle reads the log %d times", n)
	}
	w = w.restarted()
	w.load("")
	w.expect("bud_d", 7, 0, 0, 0)
	w.expect("bud_r", 7, 0, 0, 0)
}

func TestARewrittenBudgetIsCountedFromTheLines(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	config := func(zone string) string {
		return `, "timezone": "` + zone + `"` + rules(written("total", "tokens", "1000000", "total"), written("day", "tokens", "1000000", "day"))
	}
	var list []budgetsapi.Rule
	for _, cycle := range []string{"hours", "day", "week", "month", "total"} {
		r := stored(cycle, "tokens", 1<<40, cycle)
		if cycle == "hours" {
			r.CycleHours = 5
		}
		list = append(list, r)
	}
	w.store(list...)
	w.load(config("UTC"))
	w.spend(caller{}, 100, 0, 1)
	w.advance(5 * time.Hour)
	w.spend(caller{}, 10, 0, 1)
	w.flush()
	w.store()
	w.load("")
	if n := len(w.view().Rules); n != 0 {
		t.Fatalf("%d budgets are left", n)
	}
	w.advance(time.Minute)
	w.spend(caller{}, 1, 0, 1)
	list[4].CreatedAt = w.env.now()
	w.store(list...)
	w.load(config("UTC"))
	for id, want := range map[string]int64{"bud_hours": 11, "bud_day": 111, "bud_week": 111, "bud_month": 111, "bud_total": 1, "total": 111, "day": 111} {
		w.expect(id, want, 0, 0, 0)
	}
	if start := w.rule("total").CycleStart; !start.Equal(epoch) {
		t.Errorf("the total starts at %s", start)
	}
	w.load(config("Asia/Shanghai"))
	for id, want := range map[string]int64{"bud_hours": 11, "bud_day": 11, "bud_week": 111, "total": 111, "day": 11} {
		w.expect(id, want, 0, 0, 0)
	}
	list[1].ModelPattern = "small"
	w.store(list...)
	w.counted()
	w.expect("bud_day", 0, 0, 0, 0)
}

func TestAResetCountsOneBudgetAgain(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	shadow := stored("shadow", "tokens", 0, "day")
	shadow.Enforce = false
	w.store(shadow, stored("other", "tokens", 1<<40, "day"))
	config := rules(written("cfg", "tokens", "1000000", "total"), written("spend", "list_cost", "1000", "week"))
	w.load(config)
	for range 10 {
		w.spend(caller{}, 0, 300, 3)
	}
	w.begin(caller{input: 1}).end(contract.OutcomeSuccess)
	w.begin(caller{}).try("up-big", tokens(1, 0), -1, "USD").end(contract.OutcomeSuccess)
	w.flush()
	w.snapshot()
	began := w.rule("cfg").CycleStart
	w.advance(time.Minute)
	running := w.begin(caller{input: 100})
	held := w.rule("bud_shadow").Reserved
	w.advance(time.Minute)
	for _, id := range []string{"bud_shadow", "cfg", "spend"} {
		w.reset(id)
	}
	at := w.env.now()
	w.spend(caller{}, 40, 0, 8)
	w.counted()
	check := func(shadowed, reserved int64) {
		t.Helper()
		w.expect("bud_shadow", 40, 0, 0, shadowed)
		w.expect("cfg", 40, 0, 0, 0)
		w.expect("spend", 8, 0, 0, 0)
		w.expect("bud_other", 10*1500+1501+1+40, 1501, 0, 0)
		if r := w.rule("bud_shadow"); !r.CountedSince.Equal(at) || !r.CycleStart.Equal(moment(t, "2031-03-05T00:00:00Z")) || r.Reserved != reserved {
			t.Errorf("after the reset = %+v", r)
		}
		if r := w.rule("cfg"); !r.CountedSince.Equal(at) || !r.CycleStart.Equal(began) {
			t.Errorf("after the reset = %+v", r)
		}
	}
	if held != 100+5*273 {
		t.Errorf("reserved %d with 3000 output tokens in 11 attempts", held)
	}
	check(1, held)
	w.flush()
	behind := w.killed()
	running.end(contract.OutcomeCanceled)
	w = behind
	w.load(config)
	check(0, 0)
	r := w.begin(caller{input: 100})
	if got := w.rule("bud_shadow").Reserved; got != 100+5*250 {
		t.Errorf("reserved %d with 3000 output tokens in 12 attempts", got)
	}
	r.end(contract.OutcomeCanceled)
	check(1, 0)
	w = w.restarted()
	w.load(config)
	check(1, 0)
}

func TestCurrenciesNeverMix(t *testing.T) {
	const line = `{"version":1,"type":%q,"process_start":"2031-03-01T00:00:00Z","call_id":"old-%d","seq":%d,"at":"2031-03-05T0%d:00:00Z","project":"","key_id":"","parent_key_id":"","user_id":"","model":"big","direct_key":false,` +
		`%s"standard_tokens":10,"list_cost_micros":%d,"currency":%q}` + "\n"
	const usage = `"usage":{"input_tokens":0,"output_tokens":2,"cache_read_tokens":0,"cache_write_tokens":0,"cache_write_1h_tokens":0},`
	w := newWorld(t, t.TempDir(), epoch)
	text := fmt.Sprintf(line, "attempt", 1, 1, 1, usage, 100, "USD") + fmt.Sprintf(line, "attempt", 1, 2, 2, usage, 7_000, "CNY") +
		fmt.Sprintf(line, "request", 2, 0, 3, `"estimated":true,`, 20, "USD") + fmt.Sprintf(line, "request", 3, 0, 4, `"estimated":true,`, 9_000, "CNY") +
		"not a line\n" + strings.Repeat("x", 3*longestLine) + "\n" + `{"version":2,"type":"attempt","call_id":"newer"}` + "\n"
	w.write("count-2031-03-05.jsonl", text)
	w.write(metaFile, `{"version":1,"currency":"USD"}`)
	w.store(stored("first", "list_cost", 1<<40, "day"))
	w.load(`, "unpriced": "allow"`)
	w.expect("bud_first", 120, 20, 2, 0)
	w.spend(caller{}, 1, 0, 5)
	w.begin(caller{input: 1000}).end(contract.OutcomeSuccess)
	w.expect("bud_first", 125+18_264, 20+18_264, 2, 0)
	w.host.change(func(h *budgetstest.FakeHost) { h.Currency = "CNY" })
	w.begin(caller{}).try("up-big", tokens(1, 0), 4_000, "CNY").end(contract.OutcomeSuccess)
	w.begin(caller{input: 1000}).end(contract.OutcomeSuccess)
	w.expect("bud_first", 125+18_264, 20+18_264, 4, 0)
	w.store(stored("first", "list_cost", 1<<40, "day"), stored("second", "list_cost", 1<<40, "day"))
	w.counted()
	w.expect("bud_second", 125+18_264, 20+18_264, 4, 0)
	w = w.killedAfterFlush()
	w.load(`, "unpriced": "allow"`)
	w.expect("bud_first", 125+18_264, 20+18_264, 4, 0)
	w.expect("bud_second", 125+18_264, 20+18_264, 4, 0)
}

func TestNothingIsLostWhileADayIsUnreadable(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	unreadable, expired := "count-2031-03-04.jsonl", "count-2030-01-01.jsonl"
	must(t, os.Mkdir(filepath.Join(w.dir, unreadable), 0o700))
	w.write(expired, "")
	w.store(stored("t", "tokens", 1<<40, "month"))
	must(t, w.rt.Reconcile(w.config("")))
	eventually(t, "the failure is reported", func() bool { return strings.Contains(w.log.String(), "reading the count log failed") })
	for range 5 {
		w.spend(caller{}, 0, 100, 1)
	}
	w.snapshot()
	if got, err := os.ReadDir(w.dir); err != nil || len(got) != 5 {
		t.Errorf("files while a budget is incomplete = %v, %v", got, err)
	}
	p, _ := w.state().(*instance)
	outdated := p.domain.plan()
	w.advance(time.Second)
	w.reset("bud_t")
	w.expect("bud_t", 0, 0, 0, 0)
	p.domain.merge(outdated)
	if !w.rule("bud_t").Backfilling {
		t.Error("an outdated scan completes a budget that was reset later")
	}
	w.spend(caller{}, 3, 0, 1)
	must(t, os.Remove(filepath.Join(w.dir, unreadable)))
	eventually(t, "the day is read again", func() bool {
		select {
		case w.retry <- time.Time{}:
		default:
		}
		return !w.rule("bud_t").Backfilling
	})
	w.expect("bud_t", 3, 0, 0, 0)
	r := w.begin(caller{})
	if got := w.rule("bud_t").Reserved; got != 5120 {
		t.Errorf("6 attempts reserve %d, want the assumed output", got)
	}
	r.end(contract.OutcomeCanceled)
	w.snapshot()
	w.flush()
	if got := files(t, w.dir); got[snapshotFile] == "" || len(got) != 4 {
		t.Errorf("files at the end = %v", slices.Collect(maps.Keys(got)))
	}
}

func TestAClockSetBackKeepsTheCycleOfTheLines(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("d", "tokens", 1<<40, "day"))
	w.load("")
	w.spend(caller{}, 10, 0, 1)
	w = w.killedAfterFlush()
	w.advance(-26 * time.Hour)
	for range 2 {
		w.load("")
		if r := w.rule("bud_d"); r.Used != 10 || !r.CycleStart.Equal(moment(t, "2031-03-05T00:00:00Z")) {
			t.Errorf("with the clock a day behind = %+v", r)
		}
		w = w.restarted()
	}
}

func TestTheDigestFollowsWhatIsCounted(t *testing.T) {
	digest := func(change func(*budgetsapi.Rule), reset, start time.Time) string {
		r := &rule{Rule: stored("x", "tokens", 1, "total")}
		change(&r.Rule)
		r.describe("UTC")
		return r.digest(reset, start)
	}
	same := func(*budgetsapi.Rule) {}
	base := digest(same, epoch, epoch)
	if digest(func(r *budgetsapi.Rule) { r.Cap, r.Enforce, r.Note = 2, false, "note" }, epoch, epoch) != base {
		t.Error("the cap, enforce or the note changes the digest")
	}
	seen := map[string]bool{base: true}
	for _, other := range []string{
		digest(same, epoch.Add(1), epoch), digest(same, epoch, epoch.Add(1)),
		digest(func(r *budgetsapi.Rule) { r.Project = "p" }, epoch, epoch), digest(func(r *budgetsapi.Rule) { r.UserID = "p" }, epoch, epoch),
		digest(func(r *budgetsapi.Rule) { r.KeyID = "p" }, epoch, epoch), digest(func(r *budgetsapi.Rule) { r.ModelPattern = "p" }, epoch, epoch),
		digest(func(r *budgetsapi.Rule) { r.Metric = "requests" }, epoch, epoch), digest(func(r *budgetsapi.Rule) { r.CapCurrency = "USD" }, epoch, epoch),
		digest(func(r *budgetsapi.Rule) { r.Cycle = "day" }, epoch, epoch),
	} {
		if seen[other] {
			t.Error("two different budgets have one digest")
		}
		seen[other] = true
	}
}

func TestChangedConfiguredRuleRecountsAfterRestart(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.load(rules(written("c", "tokens", "1000", "day")))
	w.spend(caller{model: "big"}, 10, 0, 1)
	w.spend(caller{model: "small"}, 5, 0, 1)
	w.flush()
	w = w.restarted()
	w.load(rules(written("c", "tokens", "1000", "day", `, "model_pattern": "small"`)))
	w.expect("c", 5, 0, 0, 0)
	w = w.restarted()
	w.load(rules(written("c", "requests", "1000", "day")))
	w.expect("c", 2, 0, 0, 0)
}
