package admin_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestReloadReasonsAndLastReloadCarryOnlyVocabularyPhrases(t *testing.T) {
	const sentinel = "sentinel-secret-value-0123"
	fakeProxy := "http://user:" + sentinel + "@bad host:3128"
	appended := func(text string) func(t *testing.T, w *world) {
		return func(t *testing.T, w *world) { put(t, w.path, w.source+text) }
	}
	replaced := func(old, text string) func(t *testing.T, w *world) {
		return func(t *testing.T, w *world) { put(t, w.path, strings.Replace(w.source, old, text, 1)) }
	}
	afterState := func(text string) func(t *testing.T, w *world) {
		return func(t *testing.T, w *world) {
			put(t, w.path, strings.Replace(w.source, w.stateLine, w.stateLine+text, 1))
		}
	}
	const fixedAccount = "account file is invalid"
	for name, tc := range map[string]struct {
		mutate func(t *testing.T, w *world)
		result string
		reason string
	}{
		"static keys unknown field": {func(t *testing.T, w *world) {
			put(t, w.path, strings.Replace(w.source, "        - id: test\n", "        - id: test\n          "+sentinel+": 1\n", 1))
		}, "refused", ""},
		"yaml tag":                {appended("allow_direct_keys: !" + sentinel + " true\n"), "invalid", "wrong value type (line 15)"},
		"unknown top-level field": {appended(sentinel + ": 1\n"), "invalid", "unknown field (line 15)"},
		"unknown nested field":    {afterState("  " + sentinel + ": 1\n"), "invalid", "unknown field (line 6)"},
		"type error value":        {appended("allow_direct_keys: " + sentinel + "\n"), "invalid", "wrong value type (line 15)"},
		"duplicate key":           {appended("proxy: direct\nproxy: " + sentinel + "\n"), "invalid", "duplicate key (line 16)"},
		"syntax error":            {appended("records: [" + sentinel + "\n"), "invalid", "YAML syntax error"},
		"plugin config tag":       {appended("  - id: x\n    config:\n      k: !" + sentinel + " v\n"), "invalid", "plugin config is invalid"},
		"records value":           {appended("records:\n  detail_limit: " + sentinel + "\n"), "invalid", "records is invalid (line 16)"},
		"trusted proxies value":   {afterState("  trusted_proxies: [" + sentinel + "]\n"), "invalid", "admin.trusted_proxies is invalid (line 6)"},
		"listen value":            {replaced("listen: 127.0.0.1:0\n", "listen: "+sentinel+"\n"), "invalid", "listen is invalid"},
		"shutdown wait value":     {appended("shutdown_wait: " + sentinel + "\n"), "invalid", "shutdown_wait is invalid"},
		"events_merge_gap_value":  {appended("events:\n  merge_gap: " + sentinel + "\n"), "invalid", "events is invalid (line 16)"},
		"model table value":       {appended("models:\n  " + sentinel + ":\n    strategy: \"\"\n"), "invalid", "model table is invalid"},
		"invalid proxy":           {appended("proxy: \"" + fakeProxy + "\"\n"), "invalid", "proxy is invalid"},
		"account file syntax error": {func(t *testing.T, w *world) {
			put(t, filepath.Join(w.dir, "accounts", "a.json"), `{"adapter":"openai-compat","credential":"`+sentinel+`", `+sentinel+`}`)
		}, "invalid", fixedAccount},
		"account file with an unknown field": {func(t *testing.T, w *world) {
			put(t, filepath.Join(w.dir, "accounts", "a.json"), `{"adapter":"openai-compat","`+sentinel+`":"`+sentinel+`","models":["m"]}`)
		}, "invalid", fixedAccount},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			tc.mutate(t, w)
			status, answer := w.request(t, "POST", "/admin/v1/reload", "", w.adminKey)
			if status != 200 {
				t.Fatal(status, answer)
			}
			var seen statusAnswer
			first := w.read(t, "status", &seen)
			second := w.read(t, "status", &seen)
			for _, body := range []string{answer, first, second} {
				for _, secret := range []string{sentinel, fakeProxy, "user:" + sentinel, w.callerKey, w.upKey, w.dir, w.path} {
					if strings.Contains(body, secret) {
						t.Fatalf("%q reached the answer: %s", secret, body)
					}
				}
			}
			if seen.LastReload == nil || len(seen.LastReload.Results) != 1 {
				t.Fatal("no single last reload result", first)
			}
			got := seen.LastReload.Results[0]
			if got.Result != tc.result {
				t.Fatalf("result %q, want %q", got.Result, tc.result)
			}
			if tc.reason == "" && got.Reason != nil || tc.reason != "" && (got.Reason == nil || *got.Reason != tc.reason) {
				t.Fatalf("reason %v, want %q", got.Reason, tc.reason)
			}
			var reloaded struct {
				Results []struct {
					Reason *string `json:"reason"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(answer), &reloaded); err != nil || len(reloaded.Results) != 1 || !sameReason(reloaded.Results[0].Reason, got.Reason) {
				t.Fatalf("the reload answer %s and the status read %v disagree: %v", answer, got.Reason, err)
			}
		})
	}
}

func sameReason(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
