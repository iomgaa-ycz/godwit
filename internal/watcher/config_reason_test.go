package watcher

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
)

const reasonSentinel = "sentinel-secret-value-0123"

func TestConfigReasonIsOneVocabularyPhraseAndNeverTheFile(t *testing.T) {
	w := managementWatcher(t)
	base := "listen: 127.0.0.1:0\ndata_dir: " + w.dataDir + "\n"
	for name, tc := range map[string]struct{ body, reason string }{
		"two documents":                {base + "---\n" + reasonSentinel + ": 1\n", "more than one YAML document"},
		"syntax error":                 {base + "records: [" + reasonSentinel + "\n", "YAML syntax error"},
		"unknown top-level field":      {base + reasonSentinel + ": 1\n", "unknown field (line 3)"},
		"unknown nested field":         {base + "admin:\n  " + reasonSentinel + ": 1\n", "unknown field (line 4)"},
		"type error value":             {base + "allow_direct_keys: " + reasonSentinel + "\n", "wrong value type (line 3)"},
		"tag on a typed field":         {base + "allow_direct_keys: !" + reasonSentinel + " true\n", "wrong value type (line 3)"},
		"duplicate key":                {base + "proxy: direct\nproxy: " + reasonSentinel + "\n", "duplicate key (line 4)"},
		"empty plugin entry":           {base + "plugins:\n  -\n", "plugin entry is empty (line 4)"},
		"plugin config tag":            {base + "plugins:\n  - id: " + reasonSentinel + "\n    config:\n      k: !" + reasonSentinel + " v\n", "plugin config is invalid"},
		"plugin config key":            {base + "plugins:\n  - id: p\n    config:\n      " + reasonSentinel + ": 1\n      " + reasonSentinel + ": 2\n", "plugin config is invalid"},
		"empty model list item":        {base + "models:\n  " + reasonSentinel + ":\n    fallback: [~]\n", "model list entry is empty"},
		"model table":                  {base + "models:\n  " + reasonSentinel + ":\n    strategy: \"\"\n", "model table is invalid"},
		"policy table":                 {base + "policies:\n  " + reasonSentinel + ": {}\n", "policy table is invalid"},
		"records unknown field":        {base + "records:\n  " + reasonSentinel + ": 1\n", "records is invalid (line 4)"},
		"records error on line 5":      {base + "records:\n  detail_limit: 4\n  " + reasonSentinel + ": 1\n", "records is invalid (line 5)"},
		"records forged key":           {base + "records:\n  \"" + reasonSentinel + " (line 99)\": 1\n", "records is invalid (line 4)"},
		"merge conflict":               {base + "proxy: &p proxy\n? *p\n: " + reasonSentinel + "\n", "configuration file is invalid"},
		"records detail limit":         {base + "records:\n  detail_limit: " + reasonSentinel + "\n", "records is invalid (line 4)"},
		"trusted proxies entry":        {base + "admin:\n  state_dir: " + w.dataDir + "\n  trusted_proxies: [" + reasonSentinel + "]\n", "admin.trusted_proxies is invalid (line 5)"},
		"trusted proxies shape":        {base + "admin:\n  state_dir: " + w.dataDir + "\n  trusted_proxies: " + reasonSentinel + "\n", "wrong value type (line 5)"},
		"trusted proxies scalar entry": {base + "admin:\n  state_dir: " + w.dataDir + "\n  trusted_proxies:\n    - !!null\n", "admin.trusted_proxies is invalid (line 6)"},
		"admin secret removed":         {base + "admin:\n  secret_env: " + reasonSentinel + "\n", "admin.secret_env has been removed"},
		"admin state dir missing":      {base + "admin: {}\n", "admin.state_dir is required"},
		"admin state dir user form":    {base + "admin:\n  state_dir: \"~" + reasonSentinel + "\"\n", "admin.state_dir is invalid"},
		"proxy":                        {base + "proxy: \"http://user:" + reasonSentinel + "@bad host:3128\"\n", "proxy is invalid"},
		"listen malformed":             {"listen: " + reasonSentinel + "\ndata_dir: " + w.dataDir + "\n", "listen is invalid"},
		"listen missing":               {"data_dir: " + w.dataDir + "\n", "listen is invalid"},
		"shutdown wait":                {base + "shutdown_wait: " + reasonSentinel + "\n", "shutdown_wait is invalid"},

		"events_unknown_key":     {base + "events:\n  " + reasonSentinel + ": 1\n", "events is invalid (line 4)"},
		"events_merge_gap_value": {base + "events:\n  merge_gap: " + reasonSentinel + "\n", "events is invalid (line 4)"},
	} {
		t.Run(name, func(t *testing.T) {
			putManagementFile(t, w.configPath, tc.body)
			w.report = map[string]SourceResult{}
			w.reloadConfig(true)
			got := w.report[w.configPath]
			if got.Result != "invalid" || got.Reason == nil {
				t.Fatalf("result %+v", got)
			}
			if *got.Reason != tc.reason {
				t.Fatalf("reason %q, want %q", *got.Reason, tc.reason)
			}
			checkReasonClean(t, *got.Reason, w)
		})
	}
}

func TestConfigReasonOfErrorsThatNeedTheFileOnDisk(t *testing.T) {
	w := managementWatcher(t)
	notDir := filepath.Join(w.dataDir, "file")
	putManagementFile(t, notDir, "x")
	for name, tc := range map[string]struct{ body, reason string }{
		"comments only":           {"# " + reasonSentinel + "\n", "no YAML document"},
		"data dir missing":        {"listen: 127.0.0.1:0\ndata_dir: \"\"\n", "data_dir is required"},
		"data dir user form":      {"listen: 127.0.0.1:0\ndata_dir: \"~" + reasonSentinel + "\"\n", "data_dir is invalid"},
		"data dir not a dir":      {"listen: 127.0.0.1:0\ndata_dir: " + notDir + "\n", "data_dir is invalid"},
		"admin state dir not dir": {"listen: 127.0.0.1:0\ndata_dir: " + w.dataDir + "\nadmin:\n  state_dir: " + notDir + "\n", "admin.state_dir is invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(w.dataDir, name+".yaml")
			putManagementFile(t, path, tc.body)
			_, err := config.Load(path)
			if err == nil {
				t.Fatal("the file loaded")
			}
			w.report = map[string]SourceResult{}
			w.invalid(path, err, false)
			got := w.report[path]
			if got.Result != "invalid" || got.Reason == nil || *got.Reason != tc.reason {
				t.Fatalf("result %+v, want reason %q", got, tc.reason)
			}
			checkReasonClean(t, *got.Reason, w)
		})
	}
}

func TestUnclassifiedConfigErrorsFallBackToTheFixedPhrase(t *testing.T) {
	w := managementWatcher(t)
	path := w.configPath
	for name, err := range map[string]error{
		"unknown error":      errors.New("config file " + path + ": something " + reasonSentinel),
		"other prefix":       errors.New(reasonSentinel + " (line 7)"),
		"long text":          errors.New(strings.Repeat("字", 600)),
		"forged line":        errors.New("config file " + path + ": records: unknown field \"x (line 99)\" (line 5)"),
		"forged decode line": errors.New("config file " + path + ": " + reasonSentinel + ": decode: yaml: line 9: "),
	} {
		t.Run(name, func(t *testing.T) {
			w.report = map[string]SourceResult{}
			w.invalid(path, err, false)
			got := w.report[path]
			if got.Reason == nil || *got.Reason != config.ReasonFallback {
				t.Fatalf("reason %v, want %q", got.Reason, config.ReasonFallback)
			}
			checkReasonClean(t, *got.Reason, w)
		})
	}
}

func checkReasonClean(t *testing.T, reason string, w *Watcher) {
	t.Helper()
	for _, leak := range []string{reasonSentinel, w.dataDir, w.configPath, "/tmp", "user:"} {
		if strings.Contains(reason, leak) {
			t.Fatalf("reason %q carries %q", reason, leak)
		}
	}
}
