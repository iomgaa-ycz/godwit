package admin_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	eventsSentinel = "sentinel-secret-value-0123"
	eventsDefault  = `{"slow_first_token":{"enabled":true,"threshold":"1m0s"},"merge_gap":"5m0s","running":true,` +
		`"budget":{"records":5000000,"fragments":500000,"associations":1000000,"summaries":2000000,"inflight":50000,` +
		`"detail_items":20000000,"edges":50000000,"hits":5000000,"groups":200000,"output_bytes":8388608}}`
	eventsE1Text = "events:\n  merge_gap: 7m\n"
	eventsE1     = `{"slow_first_token":{"enabled":true,"threshold":"1m0s"},"merge_gap":"7m0s","running":true,` +
		`"budget":{"records":5000000,"fragments":500000,"associations":1000000,"summaries":2000000,"inflight":50000,` +
		`"detail_items":20000000,"edges":50000000,"hits":5000000,"groups":200000,"output_bytes":8388608}}`
	eventsE2Text = "events:\n  merge_gap: 9m\n  running: false\n"
	eventsE2     = `{"slow_first_token":{"enabled":true,"threshold":"1m0s"},"merge_gap":"9m0s","running":false,` +
		`"budget":{"records":5000000,"fragments":500000,"associations":1000000,"summaries":2000000,"inflight":50000,` +
		`"detail_items":20000000,"edges":50000000,"hits":5000000,"groups":200000,"output_bytes":8388608}}`
)

type eventsConfigAnswer struct {
	ConfigPath  string          `json:"config_path"`
	AccountsDir string          `json:"accounts_dir"`
	Records     json.RawMessage `json:"records"`
	Events      json.RawMessage `json:"events"`
}

func (w *world) config(t *testing.T) (eventsConfigAnswer, string) {
	t.Helper()
	var got eventsConfigAnswer
	body := w.read(t, "config", &got)
	return got, body
}

func (w *world) requireEvents(t *testing.T, want string) {
	t.Helper()
	if got, _ := w.config(t); string(got.Events) != want {
		t.Fatalf("events\n got %s\nwant %s", got.Events, want)
	}
}

type reloadAnswer struct {
	Results []struct {
		Source string  `json:"source"`
		Result string  `json:"result"`
		Reason *string `json:"reason"`
	} `json:"results"`
	WatchErrors []string `json:"watch_errors"`
}

func (w *world) reloadAnswer(t *testing.T) (reloadAnswer, string) {
	t.Helper()
	status, body := w.request(t, "POST", "/admin/v1/reload", "", w.adminKey)
	if status != 200 {
		t.Fatalf("reload %d %s", status, body)
	}
	var got reloadAnswer
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	return got, body
}

type rawEntries struct {
	Results    []map[string]json.RawMessage `json:"results"`
	LastReload *struct {
		Results []map[string]json.RawMessage `json:"results"`
	} `json:"last_reload"`
}

func requireEntry(t *testing.T, body string, last bool, result, reason string) {
	t.Helper()
	var got rawEntries
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	entries := got.Results
	if last {
		if got.LastReload == nil {
			t.Fatalf("no last reload: %s", body)
		}
		entries = got.LastReload.Results
	}
	want := "null"
	if reason != "" {
		want = strconv.Quote(reason)
	}
	if len(entries) != 1 || string(entries[0]["source"]) != `"config.yaml"` || string(entries[0]["result"]) != strconv.Quote(result) || string(entries[0]["reason"]) != want {
		t.Fatalf("entry %v in %s, want result %s reason %s", entries, body, result, want)
	}
}

func (w *world) requireApplied(t *testing.T) {
	t.Helper()
	got, body := w.reloadAnswer(t)
	if len(got.WatchErrors) != 0 {
		t.Fatalf("watch errors: %s", body)
	}
	for _, r := range got.Results {
		if r.Result != "applied" {
			t.Fatalf("a source was not applied: %s", body)
		}
	}
}

func TestConfigEventsFollowAReload(t *testing.T) {
	w := newWorld(t)
	w.requireEvents(t, eventsDefault)
	before, _ := w.config(t)

	var all strings.Builder
	all.WriteString("events:\n  slow_first_token:\n    enabled: false\n    threshold: 2m\n  merge_gap: 1m30s\n  running: false\n  budget:\n")
	keys := []string{"records", "fragments", "associations", "summaries", "inflight", "detail_items", "edges", "hits", "groups", "output_bytes"}
	values := make([]string, len(keys))
	for i, k := range keys {
		fmt.Fprintf(&all, "    %s: %d\n", k, 100+i)
		values[i] = fmt.Sprintf("%q:%d", k, 100+i)
	}
	put(t, w.path, w.source+all.String())
	w.requireApplied(t)
	w.requireEvents(t, `{"slow_first_token":{"enabled":false,"threshold":"2m0s"},"merge_gap":"1m30s","running":false,"budget":{`+strings.Join(values, ",")+`}}`)
	if after, _ := w.config(t); string(after.Records) != string(before.Records) {
		t.Fatalf("records changed: %s -> %s", before.Records, after.Records)
	}

	put(t, w.path, w.source)
	w.requireApplied(t)
	w.requireEvents(t, eventsDefault)

	put(t, w.path, w.source+"events:\n  merge_gap: 0\n")
	w.requireApplied(t)
	w.requireEvents(t, strings.Replace(eventsDefault, `"merge_gap":"5m0s"`, `"merge_gap":"0s"`, 1))
}

func TestConfigEventsSurviveAFailedReload(t *testing.T) {
	for _, tc := range []struct {
		name, result, reason string
		file                 func(w *world) string
	}{
		{"invalid_value", "invalid", "events is invalid (line 16)", func(w *world) string { return w.source + "events:\n  merge_gap: " + eventsSentinel + "\n" }},
		{"invalid_unknown_key", "invalid", "events is invalid (line 16)", func(w *world) string { return w.source + "events:\n  " + eventsSentinel + ": 1\n" }},
		{"invalid_key_anchor", "invalid", "events is invalid (line 15)", func(w *world) string { return w.source + "&k events: {}\n" }},
		{"invalid_merge_source", "invalid", "events is invalid (line 15)", func(w *world) string { return w.source + "<<: {!" + eventsSentinel + " events: {}}\n" }},
		{"refused", "refused", "", func(w *world) string { return w.source + "  - id: no-such-plugin\n" + eventsE2Text }},
		{"restart", "invalid", "listen, data_dir and admin changes require a restart", func(w *world) string {
			return strings.Replace(w.source, "listen: 127.0.0.1:0", "listen: 127.0.0.1:1", 1) + eventsE2Text
		}},
		{"empty", "skipped", "", func(*world) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			put(t, w.path, w.source+eventsE1Text)
			w.requireApplied(t)
			w.requireEvents(t, eventsE1)

			put(t, w.path, tc.file(w))
			_, answer := w.reloadAnswer(t)
			var seen statusAnswer
			first, second := w.read(t, "status", &seen), w.read(t, "status", &seen)
			requireEntry(t, answer, false, tc.result, tc.reason)
			requireEntry(t, first, true, tc.result, tc.reason)
			requireEntry(t, second, true, tc.result, tc.reason)
			for _, body := range []string{answer, first, second} {
				for _, leak := range []string{eventsSentinel, w.dir, w.path} {
					if strings.Contains(body, leak) {
						t.Fatalf("%q reached the answer: %s", leak, body)
					}
				}
			}
			config, body := w.config(t)
			if config.ConfigPath != w.path || config.AccountsDir != filepath.Join(w.dir, "accounts")+string(filepath.Separator) || strings.Contains(body, eventsSentinel) {
				t.Fatalf("config: %s", body)
			}
			if string(config.Events) != eventsE1 {
				t.Fatalf("a reload that did not apply changed the events: %s", config.Events)
			}
		})
	}
}

func TestConfigEventsFollowARetry(t *testing.T) {
	w := newWorld(t)
	put(t, w.path, strings.Replace(w.source, "  - id: openai-compat\n", "", 1)+eventsE2Text)
	_, answer := w.reloadAnswer(t)
	requireEntry(t, answer, false, "refused", "")
	w.requireEvents(t, eventsDefault)
	if n := len(w.table.Accounts()); n != 2 {
		t.Fatalf("%d accounts in force", n)
	}
	for _, id := range []string{"a", "b"} {
		if err := os.Remove(filepath.Join(w.dir, "accounts", id+".json")); err != nil {
			t.Fatal(err)
		}
	}
	w.requireApplied(t)
	if n := len(w.table.Accounts()); n != 0 {
		t.Fatalf("%d accounts still in force", n)
	}
	w.requireEvents(t, eventsE2)
}
