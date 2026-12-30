package pricing

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const today, tomorrow = "cost-2031-03-05.jsonl", "cost-2031-03-06.jsonl"

func (w *world) lines(dir, name string, least int) []string {
	w.t.Helper()
	var out []string
	eventually(w.t, "lines in "+name, func() bool {
		raw, _ := fs.ReadFile(os.DirFS(dir), name)
		out = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		return strings.HasSuffix(string(raw), "\n") && len(out) >= least
	})
	return out
}

func kinds(t *testing.T, lines []string) string {
	t.Helper()
	var out []string
	for _, line := range lines {
		var v struct {
			Type    string `json:"type"`
			Version string `json:"price_version"`
		}
		if err := json.Unmarshal([]byte(line), &v); err != nil || len(v.Version) != versionDigits {
			v.Type = "torn"
		}
		out = append(out, v.Type)
	}
	return strings.Join(out, " ")
}

func TestTheCostLogCanBeRecomputedOnItsOwn(t *testing.T) {
	w, dir := newWorld(t), t.TempDir()
	w.relay.SetProcessStart(time.Date(2031, 3, 5, 9, 2, 3, 0, time.FixedZone("local", 8*3600)))
	w.start(`"dir": "`+dir+`"`, offline, `"accounts": {"relay-a": {"models": {"yuan": {"currency": "CNY", "input": 2, "output": 8, "cache_read": 0.4, "cache_write": 2}, "*": {`+four+`}}}}`)
	usage := tokens(1000, 500, 0, 0, 0)
	usage[measureCacheRead], usage[measureCacheWrite] = contract.Quantity{Source: contract.SourceUnavailable}, contract.Quantity{Value: 7, Source: contract.SourceEstimated}
	delete(usage, measureCacheWrite1h)
	owner := func(c *contract.Call) {
		c.ID, c.Caller = "c1", contract.Caller{KeyID: "k1", Tags: map[string]string{contract.TagProject: "p1"}}
	}
	if got := shown(w.call(owner, use{"relay-a", "yuan", usage})); got != "859/null/account_model" {
		t.Errorf("cost = %s", got)
	}
	direct := w.call(func(c *contract.Call) { c.ID, c.DirectKey = "c2", true }, million("", "gpt-listed"))
	hit := w.begin(nil)
	hit.session = w.guard.NewMeterSession(hit.scope, hit.meters, &contract.Call{ID: "c3"})
	hit.session.CacheHit(usage)
	if len(direct.Attempts)+len(hit.end().Attempts) != 0 {
		t.Error("a call with its own key or a cache hit has a cost")
	}
	lines, at, version := w.lines(dir, today, 3), epoch.Format(time.RFC3339), w.state().PriceVersion
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	for i, want := range []string{
		`{"version":1,"type":"cost","process_start":"2031-03-05T01:02:03Z","call_id":"c1","seq":1,"at":"` + at + `","project":"p1","key_id":"k1","direct_key":false,"model":"asked","upstream_model":"yuan","account":"relay-a","adapter":"fake",` +
			`"usage":{"cache_write_tokens":7,"input_tokens":1000,"output_tokens":500},"estimated":true,"cost_micros":859,"list_cost_micros":null,"price_source":"account_model","price_version":"` + version + `"}`,
		`{"version":1,"type":"cost","process_start":"2031-03-05T01:02:03Z","call_id":"c2","seq":1,"at":"` + at + `","project":"","key_id":"","direct_key":true,"model":"asked","upstream_model":"gpt-listed","account":"","adapter":"fake",` +
			`"usage":{"cache_read_tokens":0,"cache_write_1h_tokens":0,"cache_write_tokens":0,"input_tokens":1000000,"output_tokens":0},"estimated":false,"cost_micros":null,"list_cost_micros":null,"price_source":null,"price_version":"` + version + `"}`,
	} {
		if lines[i+1] != want {
			t.Errorf("line = %s\nwant   %s", lines[i+1], want)
		}
	}
	for _, want := range []string{
		`{"version":1,"type":"prices","price_version":"` + version + `","rates":[{"currency":"CNY","rate":"7","rate_source":"builtin","rate_at":"2031-01-01T00:00:00Z"}],"catalog":{"version":"` + w.state().Catalog.Version + `","source":"builtin","fetched_at":"2031-03-04T12:00:00Z"},"table":{"currency":"USD","rates":[{"currency":"CNY","rate":"7"}],"models":[],`,
		`"accounts":[{"account":"relay-a","price_rate":"1","models":[{"model":"yuan","price":{"input":285714,"output":1142857,"cache_read":57143,"cache_write":285714,"cache_write_1h":285714},"quoted":{"currency":"CNY","input":2000000,"output":8000000,"cache_read":400000,"cache_write":2000000,"cache_write_1h":2000000}},{"model":"*","price":{"input":1000000,"output":1000000,"cache_read":1000000,"cache_write":1000000,"cache_write_1h":1000000}}]}]`,
		`{"provider":"openai","model":"gpt-listed","price":{"input":2000000,"output":10000000,"cache_read":2000000,"cache_write":2000000,"cache_write_1h":2000000}}`,
	} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("prices = %s\nwant     %s", lines[0], want)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, today)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file = %v, %v", info, err)
	}
}

func TestEveryFileStartsEachPriceVersionWithItsPrices(t *testing.T) {
	w, dir := newWorld(t), t.TempDir()
	config := `"dir": "` + dir + `", ` + offline
	must(t, os.WriteFile(filepath.Join(dir, today), []byte(`{"type":"cost","call_`), 0o600))
	w.start(config)
	old := w.begin(nil)
	w.call(nil, million("a", "gpt-listed"), million("b", "gpt-listed"))
	w.start(config, `"accounts": {"a": {"price_rate": 2}}`)
	w.call(nil, million("a", "gpt-listed"))
	old.record(million("a", "gpt-listed"))
	if got := kinds(t, w.lines(dir, today, 7)); got != "torn prices cost cost prices cost cost" {
		t.Errorf("first day = %s", got)
	}
	w.clock.advance(24 * time.Hour)
	old.record(million("a", "gpt-listed"))
	old.end()
	w.call(nil, million("a", "gpt-listed"))
	w.stop()
	again := newWorld(t)
	again.clock.advance(24 * time.Hour)
	again.start(config)
	again.call(nil, million("a", "gpt-listed"))
	again.stop()
	if got := kinds(t, w.lines(dir, tomorrow, 6)); got != "prices cost prices cost prices cost" {
		t.Errorf("second day = %s", got)
	}
}

func TestAFailingCostLogDoesNotTouchCallsAndWritesThePricesAgain(t *testing.T) {
	log := captureLog(t)
	w, dir := newWorld(t), t.TempDir()
	w.start(`"dir": "`+dir+`"`, offline)
	blocked := filepath.Join(dir, today)
	must(t, os.Mkdir(blocked, 0o700))
	for range 2 {
		if got := shown(w.call(nil, million("a", "gpt-listed"))); got != "2000000/2000000/catalog" {
			t.Errorf("cost = %s", got)
		}
	}
	eventually(t, "both failures are counted", func() bool { return w.state().CostLog.WriteErrors == 2 })
	if s := w.state().CostLog; s.Storage != "file" || !s.ErrorAt.Equal(epoch) || strings.Count(log.String(), "writing the cost log failed") != 1 {
		t.Errorf("state = %+v, log = %s", s, log)
	}
	must(t, os.Remove(blocked))
	w.call(nil, million("a", "gpt-listed"))
	if got := kinds(t, w.lines(dir, today, 2)); got != "prices cost" {
		t.Errorf("after the repair = %s", got)
	}
	w.clock.advance(24 * time.Hour)
	w.call(nil, million("a", "gpt-listed"))
	must(t, os.Remove(blocked))
	w.clock.advance(-24 * time.Hour)
	w.call(nil, million("a", "gpt-listed"))
	if got := kinds(t, w.lines(dir, today, 2)); got != "prices cost" {
		t.Errorf("after the file was removed = %s", got)
	}
}

func TestAFullQueueDropsAndCounts(t *testing.T) {
	l := newCostLog(newWorld(t).env, "", nil)
	for range costQueue + 3 {
		l.enqueue(costRecord{})
	}
	if s := l.state(); s.Dropped != 3 || s.WriteErrors != 0 {
		t.Errorf("state = %+v", s)
	}
}

func TestExpiredDaysAreRemovedWhole(t *testing.T) {
	w, dir := newWorld(t), t.TempDir()
	keep := []string{"cost-2031-03-04.jsonl", today, "cost-2031-02-30.jsonl", "cost-old.jsonl", "notes-2030-01-01.jsonl"}
	for _, name := range append([]string{"cost-2030-01-01.jsonl", "cost-2031-03-03.jsonl"}, keep...) {
		must(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	left := func(want []string) func() bool {
		return func() bool {
			found, _ := filepath.Glob(filepath.Join(dir, "*-*.jsonl"))
			return len(found) == len(want) && !slices.ContainsFunc(want, func(name string) bool { return !slices.Contains(found, filepath.Join(dir, name)) })
		}
	}
	w.start(`"dir": "`+dir+`"`, offline, `"retention_days": 3`)
	eventually(t, "three days are kept", left(append([]string{"cost-2031-03-03.jsonl"}, keep...)))
	w.start(`"dir": "`+dir+`"`, offline, `"retention_days": 2`)
	eventually(t, "two days are kept", left(keep))
	eventually(t, "the next check is set", func() bool { w.clock.advance(time.Hour); return left(keep[1:])() })
}

func TestADirectoryKeepsItsCurrency(t *testing.T) {
	dir := t.TempDir()
	at, meta := `"dir": "`+dir+`", `+offline, filepath.Join(dir, metaFile)
	refused := newWorld(t)
	if err := refused.load(at, `"currency": "EUR", "retention_days": 0`); err == nil {
		t.Fatal("a bad configuration is accepted")
	}
	w := newWorld(t)
	w.start(at)
	if err := w.load(at, `"currency": "EUR"`); err == nil || !strings.Contains(err.Error(), "USD, not EUR") {
		t.Errorf("another currency on a reload: %v", err)
	}
	w.start(memory, offline)
	eventually(t, "the directory is released", func() bool {
		w.env.domains.mu.Lock()
		defer w.env.domains.mu.Unlock()
		return len(w.env.domains.domains) == 1
	})
	w.start(at)
	w.call(nil, million("a", "gpt-listed"))
	w.lines(dir, today, 2)
	w.stop()
	if raw, err := fs.ReadFile(os.DirFS(dir), metaFile); err != nil || string(raw) != `{"version":1,"currency":"USD"}`+"\n" {
		t.Errorf("%s = %s, %v", metaFile, raw, err)
	}
	for text, currency := range map[string]string{`{"version":1,"currency":"USD"}`: "EUR", `{"version":2,"currency":"USD"}`: "USD", `{"version":1}`: "USD", `{`: "USD"} {
		must(t, os.WriteFile(meta, []byte(text), 0o600))
		if err := newWorld(t).load(at, `"currency": "`+currency+`"`); err == nil {
			t.Errorf("%s with %s is accepted", text, currency)
		}
	}
}
