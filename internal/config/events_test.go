package config

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const evSentinel = "ZQX7"

type evMod func(*ledgerapi.EventConfig)

type evAccept struct {
	label, body string
	mod         evMod
	wait        time.Duration
}

type evAcceptGroup struct {
	code  string
	cases []evAccept
}

type evReject struct {
	label, head, body string
	line              int
}

type evRejectGroup struct {
	code  string
	cases []evReject
}

type evResult struct {
	name string
	c    Config
	err  error
}

type evFile struct{ path, dir string }

func evWrite(t *testing.T, head, body string) evFile {
	t.Helper()
	if head == "" {
		head = cfgHead
	}
	path, dir := cfgFile(t, head+body)
	return evFile{path, dir}
}

func (f evFile) loads() []evResult {
	c1, e1 := Load(f.path)
	c2, e2 := LoadForReload(f.path, f.dir)
	return []evResult{{"Load", c1, e1}, {"LoadForReload", c2, e2}}
}

func evWant(mod evMod) ledgerapi.EventConfig {
	c := ledgerapi.DefaultEventConfig()
	if mod != nil {
		mod(&c)
	}
	return c
}

func evBudgetField(b *ledgerapi.EventBudget, key string) *int {
	return map[string]*int{
		"records": &b.Records, "fragments": &b.Fragments, "associations": &b.Associations,
		"summaries": &b.Summaries, "inflight": &b.Inflight, "detail_items": &b.DetailItems,
		"edges": &b.Edges, "hits": &b.Hits, "groups": &b.Groups, "output_bytes": &b.OutputBytes,
	}[key]
}

var evBudgetKeys = []string{"records", "fragments", "associations", "summaries", "inflight", "detail_items", "edges", "hits", "groups", "output_bytes"}

func evRejectsText(t *testing.T, f evFile, wantReason string) {
	t.Helper()
	for _, r := range f.loads() {
		if r.err == nil {
			t.Errorf("%s: the file loaded", r.name)
			continue
		}
		if got := Reason(r.err); got != wantReason {
			t.Errorf("%s: reason %q, want %q", r.name, got, wantReason)
		}
		if strings.Contains(Reason(r.err), evSentinel) || strings.Contains(r.err.Error(), evSentinel) {
			t.Errorf("%s: the error carries file content: %q", r.name, r.err)
		}
		if !strings.HasPrefix(r.err.Error(), "config file "+f.path+": ") {
			t.Errorf("%s: the error lost its path prefix: %q", r.name, r.err)
		}
		if IsReadFailure(r.err) {
			t.Errorf("%s: a validation failure reads as a read failure", r.name)
		}
	}
}

func evRunRejects(t *testing.T, groups []evRejectGroup) {
	t.Helper()
	for _, g := range groups {
		t.Run(g.code, func(t *testing.T) {
			for _, tc := range g.cases {
				t.Run(tc.label, func(t *testing.T) {
					evRejectsText(t, evWrite(t, tc.head, tc.body), fmt.Sprintf("events is invalid (line %d)", tc.line))
				})
			}
		})
	}
}

type evVal struct{ label, v string }

var evCommonRejected = []evVal{
	{"neg_1s", "-1s"},
	{"abc", "abc"},
	{"huge_hours", "99999999999h"},
	{"quoted60", `"60"`},
	{"int00", "00"},
	{"neg_zero", "-0"},
	{"plus_zero", "+0"},
	{"hex_zero", "0x0"},
	{"oct_zero", "0o0"},
	{"under_zero", "0_0"},
	{"hex10", "0x10"},
	{"under1000", "1_000"},
	{"plus5", "+5"},
	{"oct017", "017"},
	{"oct0o17", "0o17"},
	{"neg1", "-1"},
	{"int_abc", "!!int abc"},
	{"int_overflow", "!!int 9223372036854775808"},
	{"float_zero", "0.0"},
	{"float5", "5.0"},
	{"float_exp", "1e3"},
	{"float_dot5", ".5"},
	{"big_float", "99999999999999999999"},
	{"tag_float", "!!float 1"},
	{"bool_yes", "!!bool yes"},
	{"yes", "yes"},
	{"on", "on"},
	{"quoted_true", `"true"`},
	{"str_true", "!!str true"},
	{"quoted5", `"5"`},
	{"str5", "!!str 5"},
	{"empty_seq", "[]"},
	{"empty_map", "{}"},
	{"timestamp", "2001-12-14"},
	{"binary", "!!binary aGk="},
	{"custom_tag", "!foo 5"},
}

var (
	evThresholdOnly = []evVal{
		{"zero", "0"},
		{"int_zero", "!!int 0"},
		{"int_quoted_zero", `!!int "0"`},
		{"zero_s", "0s"},
		{"quoted_zero_s", `"0s"`},
		{"quoted_zero", `"0"`},
		{"str_zero", "!!str 0"},
		{"neg_zero_s", "-0s"},
		{"int60", "60"},
		{"int_quoted60", `!!int "60"`},
		{"int300", "300"},
		{"int_quoted7", `!!int "7"`},
		{"true_bool", "true"},
	}
	evGapOnly = []evVal{
		{"int60", "60"}, {"int_quoted60", `!!int "60"`}, {"int300", "300"}, {"int_quoted7", `!!int "7"`}, {"true_bool", "true"},
	}
	evBoolOnly = []evVal{
		{"s60", "60s"},
		{"quoted_s60", `"60s"`},
		{"s30", "30s"},
		{"ms1500", "1500ms"},
		{"zero_s", "0s"},
		{"zero", "0"},
		{"int_zero", "!!int 0"},
		{"int_quoted_zero", `!!int "0"`},
		{"int60", "60"},
		{"int300", "300"},
		{"int_quoted7", `!!int "7"`},
		{"one", "1"},
	}
	evBudgetOnly = []evVal{
		{"s60", "60s"},
		{"ms1500", "1500ms"},
		{"zero_s", "0s"},
		{"quoted_zero_s", `"0s"`},
		{"zero", "0"},
		{"int_zero", "!!int 0"},
		{"int_quoted_zero", `!!int "0"`},
		{"true_bool", "true"},
		{"false_cap", "False"},
	}
)

type evLeaf struct {
	name, pre string
	line      int
}

const (
	evSlowPre   = "events:\n  slow_first_token:\n    "
	evTopPre    = "events:\n  "
	evBudgetPre = "events:\n  budget:\n    "
)

func evLeaves() []evLeaf {
	out := []evLeaf{{"enabled", evSlowPre, 5}, {"threshold", evSlowPre, 5}, {"merge_gap", evTopPre, 4}, {"running", evTopPre, 4}}
	for _, k := range evBudgetKeys {
		out = append(out, evLeaf{k, evBudgetPre, 5})
	}
	return out
}

func evLeafCases(key, prefix string, values ...[]evVal) []evReject {
	var leaf evLeaf
	for _, l := range evLeaves() {
		if l.name == key {
			leaf = l
		}
	}
	var out []evReject
	for _, list := range values {
		for _, v := range list {
			out = append(out, evReject{label: prefix + v.label, body: leaf.pre + key + ": " + v.v + "\n", line: leaf.line})
		}
	}
	return out
}

func evDeepMerge(levels int) string {
	var b strings.Builder
	for i := range levels {
		b.WriteString(strings.Repeat("  ", i) + "<<:\n")
	}
	b.WriteString(strings.Repeat("  ", levels) + "{}\n")
	return b.String()
}

func evSharedMerge(depth int, inner string) string {
	return "<<:\n  - &s\n    <<: {}\n  - " + strings.Repeat("{<<: ", depth) + inner + strings.Repeat("}", depth) + "\n"
}

func evDeepThenShallow() string {
	return "<<:\n  - " + strings.Repeat("{<<: ", 30) + "&s {<<: {}}" + strings.Repeat("}", 30) + "\n  - *s\n"
}

func TestEventsAccepts(t *testing.T) {
	durations := []struct {
		label, v string
		d        time.Duration
	}{
		{"plain60", "60s", time.Minute},
		{"double60", `"60s"`, time.Minute},
		{"single60", "'60s'", time.Minute},
		{"tag60", "!!str 60s", time.Minute},
		{"s30", "30s", 30 * time.Second},
		{"s90", "90s", 90 * time.Second},
		{"ms1500", "1500ms", 1500 * time.Millisecond},
		{"h1", "1h", time.Hour},
		{"us1", "1us", time.Microsecond},
		{"micro1", "1µs", time.Microsecond},
	}
	var a08, a08b []evAccept
	for _, d := range durations {
		a08 = append(a08, evAccept{label: d.label, body: evSlowPre + "threshold: " + d.v + "\n", mod: func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Threshold = d.d }})
		a08b = append(a08b, evAccept{label: d.label, body: evTopPre + "merge_gap: " + d.v + "\n", mod: func(c *ledgerapi.EventConfig) { c.MergeGap = d.d }})
	}
	var a09 []evAccept
	for _, v := range []evVal{
		{"zero", "0"},
		{"int_zero", "!!int 0"},
		{"int_quoted_zero", `!!int "0"`},
		{"quoted_zero", `"0"`},
		{"str_zero", "!!str 0"},
		{"zero_s", "0s"},
		{"quoted_zero_s", `"0s"`},
		{"neg_zero_s", "-0s"},
	} {
		a09 = append(a09, evAccept{label: v.label, body: evTopPre + "merge_gap: " + v.v + "\n", mod: func(c *ledgerapi.EventConfig) { c.MergeGap = 0 }})
	}
	a09 = append(a09, evAccept{label: "unset", body: evTopPre + "running: true\n"})
	var a10 []evAccept
	for _, key := range []string{"enabled", "running"} {
		for _, v := range []string{"true", "True", "TRUE", "false", "False", "FALSE"} {
			want := strings.EqualFold(v, "true")
			spelling := "lower"
			if v == strings.ToUpper(v) {
				spelling = "upper"
			} else if v != strings.ToLower(v) {
				spelling = "title"
			}
			body := evTopPre + key + ": " + v + "\n"
			mod := evMod(func(c *ledgerapi.EventConfig) { c.InFlight = want })
			if key == "enabled" {
				body = evSlowPre + key + ": " + v + "\n"
				mod = func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Enabled = want }
			}
			a10 = append(a10, evAccept{label: key + "_" + strings.ToLower(v) + "_" + spelling, body: body, mod: mod})
		}
	}
	var a11 []evAccept
	for i, key := range evBudgetKeys {
		n := 1001 + i
		switch i {
		case 0:
			n = 60
		case 1:
			n = 300
		}
		a11 = append(a11, evAccept{label: key, body: evBudgetPre + key + ": " + strconv.Itoa(n) + "\n", mod: func(c *ledgerapi.EventConfig) { *evBudgetField(&c.Budget, key) = n }})
	}
	var all strings.Builder
	all.WriteString("events:\n  slow_first_token:\n    enabled: false\n    threshold: 90s\n  merge_gap: 0\n  running: false\n  budget:\n")
	for i, key := range evBudgetKeys {
		all.WriteString("    " + key + ": " + strconv.Itoa(7000+i) + "\n")
	}
	everything := func(c *ledgerapi.EventConfig) {
		c.SlowFirstToken = ledgerapi.SlowFirstTokenConfig{Threshold: 90 * time.Second}
		c.MergeGap, c.InFlight = 0, false
		for i, key := range evBudgetKeys {
			*evBudgetField(&c.Budget, key) = 7000 + i
		}
	}
	groups := []evAcceptGroup{
		{"A01", []evAccept{{label: "unset"}}},
		{"A02", []evAccept{{label: "empty_mapping", body: "events: {}\n"}}},
		{"A03", []evAccept{{label: "comment", body: "events: {} # note\n"}}},
		{"A04", []evAccept{{label: "tagged_mapping", body: "events: !!map {}\n"}}},
		{"A04b", []evAccept{{label: "tagged_block", body: "events: !!map\n  running: false\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }}}},
		{"A05", []evAccept{
			{label: "plain", body: "events:\n  slow_first_token: {}\n"},
			{label: "tagged", body: "events:\n  slow_first_token: !!map {}\n"},
		}},
		{"A06", []evAccept{
			{label: "plain", body: "events:\n  budget: {}\n"},
			{label: "tagged", body: "events:\n  budget: !!map {}\n"},
		}},
		{"A07", []evAccept{{label: "flow", body: "events: {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }}}},
		{"A07b", []evAccept{{label: "tagged_children", body: "events:\n  slow_first_token: !!map {enabled: false}\n  budget: !!map {records: 7}\n", mod: func(c *ledgerapi.EventConfig) {
			c.SlowFirstToken.Enabled, c.Budget.Records = false, 7
		}}}},
		{"A08", a08},
		{"A08b", a08b},
		{"A09", a09},
		{"A10", a10},
		{"A11", a11},
		{"A11b", []evAccept{{label: "int_quoted7", body: evBudgetPre + "hits: !!int \"7\"\n", mod: func(c *ledgerapi.EventConfig) { c.Budget.Hits = 7 }}}},
		{"A11c", []evAccept{{label: "max_int", body: evBudgetPre + "edges: " + strconv.Itoa(math.MaxInt) + "\n", mod: func(c *ledgerapi.EventConfig) { c.Budget.Edges = math.MaxInt }}}},
		{"A12", []evAccept{{label: "everything", body: all.String(), mod: everything}}},
		{"A12b", []evAccept{{label: "enabled_off", body: evSlowPre + "enabled: false\n", mod: func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Enabled = false }}}},
		{"A12c", []evAccept{{label: "running_off", body: evTopPre + "running: false\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }}}},
		{"A13", []evAccept{{label: "same_file", body: "events:\n  merge_gap: 90s\n", mod: func(c *ledgerapi.EventConfig) { c.MergeGap = 90 * time.Second }}}},
		{"A14", []evAccept{
			{label: "empty_merge", body: "<<: {}\n"},
			{label: "other_key", body: "<<: {shutdown_wait: 20m}\n", wait: 20 * time.Minute},
			{label: "with_explicit_events", body: "<<: {shutdown_wait: 20m}\nevents: {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }, wait: 20 * time.Minute},
		}},
		{"A15", []evAccept{
			{label: "root_tag", body: "!!str events: {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "root_nonspecific", body: "! events: {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "root_double", body: "\"events\": {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "root_single", body: "'events': {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "root_complex", body: "? events\n: {running: false}\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "events_tag", body: "events:\n  !!str running: false\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "events_quoted", body: "events:\n  \"running\": false\n", mod: func(c *ledgerapi.EventConfig) { c.InFlight = false }},
			{label: "slow_tag", body: evSlowPre + "!!str enabled: false\n", mod: func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Enabled = false }},
			{label: "slow_quoted", body: evSlowPre + "\"enabled\": false\n", mod: func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Enabled = false }},
			{label: "budget_tag", body: evBudgetPre + "!!str records: 7\n", mod: func(c *ledgerapi.EventConfig) { c.Budget.Records = 7 }},
			{label: "budget_quoted", body: evBudgetPre + "\"records\": 7\n", mod: func(c *ledgerapi.EventConfig) { c.Budget.Records = 7 }},
		}},
		{"A16", []evAccept{{label: "merge_32", body: evDeepMerge(32)}}},
		{"A17", []evAccept{
			{label: "shared_at_32", body: evSharedMerge(30, "*s")},
			{label: "expanded_at_32", body: evSharedMerge(30, "{<<: {}}")},
			{label: "deep_then_shallow", body: evDeepThenShallow()},
		}},
	}
	for _, g := range groups {
		t.Run(g.code, func(t *testing.T) {
			for _, tc := range g.cases {
				t.Run(tc.label, func(t *testing.T) {
					f := evWrite(t, "", tc.body)
					want := evWant(tc.mod)
					for _, r := range f.loads() {
						if r.err != nil {
							t.Errorf("%s: %v", r.name, r.err)
							continue
						}
						if r.c.Events != want {
							t.Errorf("%s: events %+v, want %+v", r.name, r.c.Events, want)
						}
						if tc.wait != 0 && r.c.ShutdownWait != tc.wait {
							t.Errorf("%s: shutdown_wait %v, want %v", r.name, r.c.ShutdownWait, tc.wait)
						}
					}
				})
			}
		})
	}
}

func evNulls() evRejectGroup {
	g := evRejectGroup{code: "R23"}
	for _, l := range evLeaves() {
		for _, f := range []evVal{{"tilde", "~"}, {"null", "null"}, {"empty", ""}} {
			body := l.pre + l.name + ":"
			if f.v != "" {
				body += " " + f.v
			}
			g.cases = append(g.cases, evReject{label: l.name + "_" + f.label, body: body + "\n", line: l.line})
		}
	}
	return g
}

func evKeys() evRejectGroup {
	g := evRejectGroup{code: "R24"}
	kinds := []evVal{{"unknown", evSentinel + ": 1"}, {"case", "Merge_Gap: 1"}, {"merge", "<<: {}"}, {"int_key", "1:"}, {"complex_key", "? [x]"}, {"null_key", "~: 1"}}
	layers := []struct{ name, pre string }{{"events", evTopPre}, {"slow", evSlowPre}, {"budget", evBudgetPre}}
	for _, l := range layers {
		for _, k := range kinds {
			g.cases = append(g.cases, evReject{label: l.name + "_" + k.label, body: l.pre + k.v + "\n", line: strings.Count(l.pre, "\n") + 3})
		}
	}
	return g
}

func evAliasGroup() evRejectGroup {
	return evRejectGroup{code: "R28", cases: []evReject{
		{label: "merge_gap", body: "shutdown_wait: &w 15m\n" + evTopPre + "merge_gap: *w\n", line: 5},
		{label: "threshold", body: "shutdown_wait: &w 15m\n" + evSlowPre + "threshold: *w\n", line: 6},
		{label: "enabled", body: "shutdown_wait: &w 15m\n" + evSlowPre + "enabled: *w\n", line: 6},
		{label: "running", body: "shutdown_wait: &w 15m\n" + evTopPre + "running: *w\n", line: 5},
		{label: "budget", body: "shutdown_wait: &w 15m\nevents:\n  budget: {records: *w}\n", line: 5},
		{label: "same_text_bool", body: "allow_direct_keys: &true true\n" + evTopPre + "running: *true\n", line: 5},
		{label: "same_text_duration", body: "shutdown_wait: &15m 15m\n" + evTopPre + "merge_gap: *15m\n", line: 5},
	}}
}

func TestEventsRejects(t *testing.T) {
	ledgerPlugin := "plugins:\n  - id: ledger\n    config:\n      dir: ./ledger\n      retention_days: *n\n"
	groups := []evRejectGroup{
		{"R01", []evReject{{label: "empty", body: "events:\n", line: 3}}},
		{"R02", []evReject{{label: "tilde", body: "events: ~\n", line: 3}}},
		{"R03", []evReject{{label: "null", body: "events: null\n", line: 3}}},
		{"R04", []evReject{{label: "null_tag", body: "events: !!null {}\n", line: 3}}},
		{"R05", []evReject{{label: "str_tag", body: "events: !!str {}\n", line: 3}}},
		{"R06", []evReject{{label: "custom_tag", body: "events: !" + evSentinel + " {running: false}\n", line: 3}}},
		{"R07", []evReject{{label: "set_tag", body: "events: !!set {running: false}\n", line: 3}}},
		{"R08", []evReject{{label: "null_tag_block", body: "events: !!null\n  running: false\n", line: 3}}},
		{"R09", []evReject{{label: "scalar_map_tag", body: "events: !!map 5\n", line: 3}}},
		{"R10", []evReject{
			{label: "number", body: "events: 5\n", line: 3},
			{label: "empty_sequence", body: "events: []\n", line: 3},
			{label: "sequence", body: "events: [1]\n", line: 3},
			{label: "bool", body: "events: true\n", line: 3},
		}},
		{"R11", []evReject{{label: "alias", body: "records: &r {}\nevents: *r\n", line: 4}}},
		{"R12", []evReject{
			{label: "tilde", body: "events:\n  slow_first_token: ~\n", line: 4},
			{label: "null", body: "events:\n  slow_first_token: null\n", line: 4},
			{label: "empty", body: "events:\n  slow_first_token:\n", line: 4},
		}},
		{"R13", []evReject{
			{label: "tilde", body: "events:\n  budget: ~\n", line: 4},
			{label: "null", body: "events:\n  budget: null\n", line: 4},
			{label: "empty", body: "events:\n  budget:\n", line: 4},
		}},
		{"R14", []evReject{{label: "null_tag", body: "events:\n  slow_first_token: !!null {}\n", line: 4}}},
		{"R15", []evReject{{label: "str_tag", body: "events:\n  slow_first_token: !!str {}\n", line: 4}}},
		{"R16", []evReject{{label: "custom_tag", body: "events:\n  slow_first_token: !" + evSentinel + " {enabled: true}\n", line: 4}}},
		{"R17", []evReject{{label: "null_tag", body: "events:\n  budget: !!null {}\n", line: 4}}},
		{"R18", []evReject{{label: "str_tag", body: "events:\n  budget: !!str {}\n", line: 4}}},
		{"R19", []evReject{{label: "custom_tag", body: "events:\n  budget: !" + evSentinel + " {records: 5}\n", line: 4}}},
		{"R20", []evReject{{label: "scalar_map_tag", body: "events:\n  slow_first_token: !!map 7\n", line: 4}}},
		{"R21", []evReject{{label: "scalar_map_tag", body: "events:\n  budget: !!map 7\n", line: 4}}},
		{"R22", []evReject{
			{label: "slow_bool", body: "events:\n  slow_first_token: true\n", line: 4},
			{label: "budget_sequence", body: "events:\n  budget: [1]\n", line: 4},
			{label: "budget_number", body: "events:\n  budget: 5\n", line: 4},
		}},
		evNulls(),
		evKeys(),
		{"R25", []evReject{
			{label: "events_running_dup", body: "events:\n  running: true\n  running: false\n", line: 5},
			{label: "events_running_dup_split", body: "events:\n  running: true\n  running:\n    false\n", line: 5},
			{label: "slow_enabled_dup", body: evSlowPre + "enabled: true\n    enabled: false\n", line: 6},
			{label: "budget_records_dup", body: evBudgetPre + "records: 5\n    records: 6\n", line: 6},
		}},
		{"R26", []evReject{
			{label: "events_running_tag", body: "events:\n  !" + evSentinel + " running: false\n", line: 4},
			{label: "slow_enabled_tag", body: evSlowPre + "!" + evSentinel + " enabled: false\n", line: 5},
			{label: "budget_records_tag", body: evBudgetPre + "!" + evSentinel + " records: 5\n", line: 5},
			{label: "events_running_binary", body: "events:\n  !!binary cnVubmluZw==: false\n", line: 4},
		}},
		{"R27", []evReject{
			{label: "events_value_anchor", body: "events: &a {}\n", line: 3},
			{label: "events_tagged_anchor", body: "events: !!map &a {}\n", line: 3},
			{label: "slow_anchor", body: "events:\n  slow_first_token: &s {}\n", line: 4},
			{label: "budget_anchor", body: "events:\n  budget: &b {}\n", line: 4},
			{label: "enabled_anchor", body: evSlowPre + "enabled: &t true\n", line: 5},
			{label: "threshold_anchor", body: evSlowPre + "threshold: &t 90s\n", line: 5},
			{label: "merge_gap_anchor", body: evTopPre + "merge_gap: &t 0s\n", line: 4},
			{label: "running_anchor", body: evTopPre + "running: &t false\n", line: 4},
			{label: "budget_value_anchor", body: "events:\n  budget: {groups: &n 30}\n", line: 4},
			{label: "key_anchor", body: "events: {&k running: false}\n", line: 3},
		}},
		evAliasGroup(),
		{"R29", []evReject{{label: "cross_section", body: "events:\n  budget:\n    groups: &n 30\n" + ledgerPlugin, line: 5}}},
		{"R30", []evReject{{label: "alias_source", body: "plugins:\n  - id: p\n    config: &b {events: {running: false}}\n<<: *b\n", line: 5}}},
		{"R31", []evReject{{label: "inline", body: "<<: {events: {running: false}}\n", line: 3}}},
		{"R32", []evReject{{label: "sequence", body: "<<: [{events: {}}]\n", line: 3}}},
		{"R33", []evReject{{label: "shadowed", body: "<<: {events: null}\nevents: {}\n", line: 3}}},
		{"R34", []evReject{
			{label: "nested_inline", body: "<<:\n  <<:\n    events: {}\n", line: 5},
			{label: "nested_alias", body: "plugins:\n  - id: p\n    config: &b {<<: {events: {}}}\n<<: *b\n", line: 5},
		}},
		{"R35", evLeafCases("threshold", "", evCommonRejected, evThresholdOnly)},
		{"R36", evLeafCases("merge_gap", "", evCommonRejected, evGapOnly)},
		{"R39", []evReject{
			{label: "enabled_false_threshold_sentinel", body: evSlowPre + "enabled: false\n    threshold: " + evSentinel + "\n", line: 6},
			{label: "enabled_false_threshold_zero_s", body: evSlowPre + "enabled: false\n    threshold: 0s\n", line: 6},
			{label: "running_false_inflight_sentinel", body: "events:\n  running: false\n  budget:\n    inflight: " + evSentinel + "\n", line: 6},
			{label: "running_false_inflight_zero", body: "events:\n  running: false\n  budget:\n    inflight: 0\n", line: 6},
		}},
		{"R40", []evReject{
			{label: "value_on_the_next_line", body: "events:\n  merge_gap:\n    -1s\n", line: 5},
			{label: "second_key_split", body: "events:\n  running: false\n  merge_gap:\n    -1s\n", line: 6},
			{label: "crlf", body: strings.ReplaceAll("events:\n  merge_gap: -1s\n", "\n", "\r\n"), line: 4},
			{label: "nel", body: strings.ReplaceAll("events:\n  merge_gap: -1s\n", "\n", "\u0085"), line: 4},
			{label: "ls", body: strings.ReplaceAll("events:\n  merge_gap: -1s\n", "\n", " "), line: 4},
			{label: "ps", body: strings.ReplaceAll("events:\n  merge_gap: -1s\n", "\n", " "), line: 4},
			{label: "multiline_value", body: "events:\n  merge_gap: \"1\n    s\"\n", line: 4},
			{label: "sentinel_tag", body: "events:\n  merge_gap: !" + evSentinel + " 1s\n", line: 4},
		}},
		{"R42", []evReject{
			{label: "key_anchor", body: "&k events: {}\n", line: 3},
			{
				label: "key_anchor_cross", head: "listen: \"127.0.0.1:8317\"\ndata_dir: &d \"DIR\"\n",
				body: "&d events: {}\nplugins:\n  - id: ledger\n    config:\n      dir: *d\n", line: 3,
			},
		}},
		{"R43", []evReject{
			{label: "tag_custom", body: "!" + evSentinel + " events: {}\n", line: 3},
			{label: "tag_binary", body: "!!binary ZXZlbnRz: {}\n", line: 3},
			{label: "tag_merge", body: "!!merge events: {}\n", line: 3},
			{label: "alias_key", body: "plugins:\n  - id: p\n    config:\n      x: &k events\n*k : {running: false}\n", line: 7},
		}},
		{"R44", []evReject{
			{label: "custom_tag_shadowed", body: "<<: {!" + evSentinel + " events: null}\nevents: {}\n", line: 3},
			{label: "custom_tag", body: "<<: {!" + evSentinel + " events: {running: false}}\n", line: 3},
			{label: "binary", body: "<<: {!!binary ZXZlbnRz: {running: false}}\n", line: 3},
			{label: "alias_key", body: "plugins:\n  - id: p\n    config:\n      x: &k events\n<<: {*k : {running: false}}\n", line: 7},
			{label: "quoted", body: "<<: {\"events\": {running: false}}\n", line: 3},
		}},
		{"R45", []evReject{{label: "too_deep", body: evDeepMerge(33), line: 35}}},
		{"R46", []evReject{
			{label: "merge_before_entry", body: "events: !!str {}\nplugins:\n  - id: p\n    config: &b {events: {running: false}}\n<<: *b\n", line: 6},
			{
				label: "merge_before_subtree", body: "shutdown_wait: &w 15m\nevents:\n  merge_gap: *w\nplugins:\n  - id: p\n    config: &b {events: {running: false}}\n<<: *b\n",
				line: 8,
			},
			{label: "alias_before_unknown_key", body: "shutdown_wait: &w 15m\nevents:\n  " + evSentinel + ": 1\n  merge_gap: *w\n", line: 6},
		}},
		{"R47", []evReject{
			{label: "shared_at_33", body: evSharedMerge(31, "*s"), line: 5},
			{label: "expanded_at_33", body: evSharedMerge(31, "{<<: {}}"), line: 6},
		}},
	}
	boolGroup, budgetGroup := evRejectGroup{code: "R37"}, evRejectGroup{code: "R38"}
	for _, k := range []string{"enabled", "running"} {
		boolGroup.cases = append(boolGroup.cases, evLeafCases(k, k+"_", evCommonRejected, evBoolOnly)...)
	}
	for _, k := range evBudgetKeys {
		budgetGroup.cases = append(budgetGroup.cases, evLeafCases(k, k+"_", evCommonRejected, evBudgetOnly)...)
	}
	evRunRejects(t, append(groups, boolGroup, budgetGroup))

	t.Run("R11b", func(t *testing.T) {
		f := evWrite(t, "", "events: *x\n")
		for _, r := range f.loads() {
			if r.err == nil || Reason(r.err) != "YAML syntax error" || IsReadFailure(r.err) {
				t.Errorf("%s: %v (%q)", r.name, r.err, Reason(r.err))
			}
		}
	})
	t.Run("R41", func(t *testing.T) {
		for label, tc := range map[string]struct{ body, reason string }{
			"events_dup": {"events: {}\nevents: {}\n", "duplicate key (line 4)"},
			"event_typo": {"event: {}\n", "unknown field (line 3)"},
		} {
			t.Run(label, func(t *testing.T) {
				for _, r := range evWrite(t, "", tc.body).loads() {
					if r.err == nil || Reason(r.err) != tc.reason || IsReadFailure(r.err) {
						t.Errorf("%s: %v (%q), want %q", r.name, r.err, Reason(r.err), tc.reason)
					}
				}
			})
		}
	})
	t.Run("R41b", func(t *testing.T) {
		t.Run("alias_key_and_plain", func(t *testing.T) {
			f := evWrite(t, "", "plugins:\n  - id: p\n    config:\n      x: &k events\n*k : {}\nevents: {}\n")
			for _, r := range f.loads() {
				if r.err == nil || Reason(r.err) != ReasonFallback || IsReadFailure(r.err) {
					t.Errorf("%s: %v (%q)", r.name, r.err, Reason(r.err))
				}
			}
		})
	})
}

func TestEventsRejectionsCarryNoContent(t *testing.T) {
	for _, tc := range []struct {
		label, body string
		line        int
	}{
		{"value_threshold", evSlowPre + "threshold: " + evSentinel + "\n", 5},
		{"value_merge_gap", evTopPre + "merge_gap: " + evSentinel + "\n", 4},
		{"value_budget", evBudgetPre + "records: " + evSentinel + "\n", 5},
		{"value_bool", evTopPre + "running: " + evSentinel + "\n", 4},
		{"unknown_key", evTopPre + evSentinel + ": 1\n", 4},
		{"tag", evTopPre + "running: !" + evSentinel + " false\n", 4},
		{"container_tag", "events: !" + evSentinel + " {}\n", 3},
		{"forged_line_key", "events:\n  \"" + evSentinel + " (line 99)\": 1\n", 4},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := evWrite(t, "", tc.body)
			for _, r := range f.loads() {
				if r.err == nil {
					t.Fatalf("%s: the file loaded", r.name)
				}
				if got, want := Reason(r.err), fmt.Sprintf("events is invalid (line %d)", tc.line); got != want {
					t.Fatalf("%s: reason %q, want %q", r.name, got, want)
				}
				if strings.Contains(Reason(r.err), evSentinel) {
					t.Fatalf("%s: the reason carries file content: %q", r.name, Reason(r.err))
				}
				if strings.Contains(r.err.Error(), evSentinel) {
					t.Fatalf("%s: the error text carries file content: %q", r.name, r.err)
				}
			}
		})
	}
}

func TestEventsResolvedCheckIsAFixedRule(t *testing.T) {
	check := func(t *testing.T, c ledgerapi.EventConfig) {
		t.Helper()
		err := checkEventsResolved(c)
		if err == nil {
			t.Fatal("an invalid value passed the final check")
		}
		if err.Error() != errEventsResolved.Error() {
			t.Fatalf("the final check carries more than its fixed text: %q", err)
		}
		if got := Reason(err); got != "events is invalid" {
			t.Fatalf("reason %q", got)
		}
	}
	t.Run("merge_gap", func(t *testing.T) {
		c := ledgerapi.DefaultEventConfig()
		c.MergeGap = -7777777
		check(t, c)
	})
	t.Run("budget", func(t *testing.T) {
		c := ledgerapi.DefaultEventConfig()
		c.Budget.Groups = -8888881
		check(t, c)
	})
	t.Run("threshold", func(t *testing.T) {
		for _, d := range []time.Duration{0, -9999991} {
			c := ledgerapi.DefaultEventConfig()
			c.SlowFirstToken.Threshold = d
			check(t, c)
		}
	})
	t.Run("validate_renders_the_value", func(t *testing.T) {
		c := ledgerapi.DefaultEventConfig()
		c.MergeGap = -7777777
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "-7.777777ms") {
			t.Fatalf("Validate does not render the value: %v", err)
		}
		c = ledgerapi.DefaultEventConfig()
		c.Budget.Groups = -8888881
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "8888881") {
			t.Fatalf("Validate does not render the value: %v", err)
		}
		c = ledgerapi.DefaultEventConfig()
		c.SlowFirstToken.Threshold = -9999991
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "-9.999991ms") {
			t.Fatalf("Validate does not render the value: %v", err)
		}
		if err := checkEventsResolved(ledgerapi.DefaultEventConfig()); err != nil {
			t.Fatalf("the defaults fail the final check: %v", err)
		}
	})
}

const evPlugins = "plugins:\n  - id: ledger\n    config:\n      dir: ./ledger\n      retention_days: 30\n  - id: other\n    config: {a: 1, b: [x, y]}\n"

func evPluginBytes(t *testing.T, c Config) [][]byte {
	t.Helper()
	out := make([][]byte, 0, len(c.Plugins))
	for _, p := range c.Plugins {
		out = append(out, append([]byte(p.ID+"="), p.Config...))
	}
	return out
}

func TestEventsDoNotChangePluginBytes(t *testing.T) {
	t.Run("Plain", func(t *testing.T) {
		a := cfgOK(t, cfgHead+"events:\n  running: false\n  merge_gap: 0\n  budget: {records: 7}\n"+evPlugins)
		b := cfgOK(t, cfgHead+"# a note\n\n\"events\":\n\n  budget: {records: 9}\n  running: true\n  slow_first_token: {threshold: 2m}\n"+evPlugins)
		c := cfgOK(t, cfgHead+evPlugins)
		if a.Events == b.Events || a.Events == c.Events {
			t.Fatal("the three files do not differ in their events")
		}
		for _, other := range []Config{b, c} {
			if !reflect.DeepEqual(a.Plugins, other.Plugins) {
				t.Fatalf("the plugin entries changed with the events text:\n%q\n%q", evPluginBytes(t, a), evPluginBytes(t, other))
			}
			for i := range a.Plugins {
				if a.Plugins[i].ID != other.Plugins[i].ID || !bytes.Equal(a.Plugins[i].Config, other.Plugins[i].Config) {
					t.Fatalf("plugin %d changed with the events text", i)
				}
			}
		}
	})
	t.Run("SubtreeAnchor", func(t *testing.T) {
		plugin := "plugins:\n  - id: ledger\n    config:\n      dir: ./ledger\n      retention_days: *n\n"
		path, _ := cfgFile(t, cfgHead+"events:\n  budget: {groups: &n 30}\n"+plugin)
		_, err := Load(path)
		if err == nil {
			other := cfgOK(t, cfgHead+"events:\n  budget: {groups: &n 31}\n"+plugin)
			first := cfgOK(t, cfgHead+"events:\n  budget: {groups: &n 30}\n"+plugin)
			t.Fatalf("the anchor was accepted and the plugin bytes follow the events text: %q, %q", first.Plugins[0].Config, other.Plugins[0].Config)
		}
		if got := Reason(err); got != "events is invalid (line 4)" {
			t.Fatalf("reason %q", got)
		}
	})
	t.Run("KeyAnchor", func(t *testing.T) {
		head := "listen: \"127.0.0.1:8317\"\ndata_dir: &d \"DIR\"\n"
		plugin := "plugins:\n  - id: ledger\n    config:\n      dir: *d\n"
		plain := cfgOK(t, head+"events: {}\n"+plugin)
		if !strings.Contains(string(plain.Plugins[0].Config), plain.DataDir) {
			t.Fatalf("the control plugin config %q does not carry the data directory", plain.Plugins[0].Config)
		}
		path, _ := cfgFile(t, head+"&d events: {}\n"+plugin)
		c, err := Load(path)
		if err == nil {
			t.Fatalf("the key anchor was accepted and the plugin dir became %q", c.Plugins[0].Config)
		}
		if got := Reason(err); got != "events is invalid (line 3)" {
			t.Fatalf("reason %q", got)
		}
	})
}

func evExample(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestExampleConfigEventsLoadAsDefaults(t *testing.T) {
	dir := t.TempDir()
	text := strings.ReplaceAll(string(evExample(t)), "/srv/godwit/data", dir)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Events != ledgerapi.DefaultEventConfig() {
		t.Fatalf("the example events are %+v, want the defaults", c.Events)
	}
}

func TestExampleEventsBlockWritesEveryKey(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal(evExample(t), &doc); err != nil {
		t.Fatal(err)
	}
	var events *yaml.Node
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "events" {
			events = root.Content[i+1]
		}
	}
	if events == nil || events.Kind != yaml.MappingNode {
		t.Fatal("the example has no events mapping")
	}
	keys := func(n *yaml.Node) map[string]*yaml.Node {
		t.Helper()
		out := map[string]*yaml.Node{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				t.Fatalf("line %d: a key is not a scalar", k.Line)
			}
			if _, dup := out[k.Value]; dup {
				t.Fatalf("line %d: %s is written twice", k.Line, k.Value)
			}
			out[k.Value] = n.Content[i+1]
		}
		return out
	}
	want := func(m map[string]*yaml.Node, names ...string) {
		t.Helper()
		if len(m) != len(names) {
			t.Fatalf("the keys are not exactly %v", names)
		}
		for _, name := range names {
			if m[name] == nil {
				t.Fatalf("the example does not write %s", name)
			}
		}
	}
	top := keys(events)
	want(top, "slow_first_token", "merge_gap", "running", "budget")
	slow := keys(top["slow_first_token"])
	want(slow, "enabled", "threshold")
	budget := keys(top["budget"])
	want(budget, evBudgetKeys...)
	leaf := func(n *yaml.Node, tag string, quoted bool) {
		t.Helper()
		if n.Kind != yaml.ScalarNode || n.ShortTag() != tag || (n.Style&yaml.DoubleQuotedStyle != 0) != quoted || (!quoted && n.Style != 0) {
			t.Errorf("line %d: the value is not written as %s (quoted %v)", n.Line, tag, quoted)
		}
	}
	leaf(slow["enabled"], "!!bool", false)
	leaf(slow["threshold"], "!!str", true)
	leaf(top["merge_gap"], "!!str", true)
	leaf(top["running"], "!!bool", false)
	for _, k := range evBudgetKeys {
		leaf(budget[k], "!!int", false)
	}
}

func TestReasonVocabularyIsListedInReloadSourceReason(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "admin", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Description string `yaml:"description"`
					Type        any    `yaml:"type"`
					MaxLength   int    `yaml:"maxLength"`
				} `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	reason := spec.Components.Schemas["ReloadSource"].Properties["reason"]
	text := strings.Join(strings.Fields(reason.Description), " ")
	phrase := "`" + reasonEvents + "`"
	list := strings.Index(text, "The closed list is")
	at := strings.Index(text, phrase)
	if end := strings.Index(text, "and, for an error none of them covers"); list < 0 || at < list || end < at {
		t.Fatalf("%s is not inside the closed list of ReloadSource.reason", phrase)
	}
	if reason.MaxLength != 512 || !reflect.DeepEqual(reason.Type, []any{"string", "null"}) {
		t.Fatalf("maxLength %d, type %v", reason.MaxLength, reason.Type)
	}
}
