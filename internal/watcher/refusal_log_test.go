package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const logMarker = "ZQX7"

type captured struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type capture struct {
	mu   sync.Mutex
	recs []captured
}

func (c *capture) Enabled(context.Context, slog.Level) bool { return true }

func (c *capture) Handle(_ context.Context, r slog.Record) error {
	rec := captured{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recs = append(c.recs, rec)
	return nil
}

func (c *capture) WithAttrs([]slog.Attr) slog.Handler { return c }

func (c *capture) WithGroup(string) slog.Handler { return c }

func (c *capture) take() []captured {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.recs
	c.recs = nil
	return out
}

func loggingWatcher(t *testing.T) (*Watcher, *capture) {
	t.Helper()
	w := managementWatcher(t)
	logs := &capture{}
	w.log = slog.New(logs)
	w.g = hook.NewGuard(w.log)
	return w, logs
}

func (w *Watcher) count(event string) uint64 { return w.g.Counts()[hook.Key{Slot: Slot, Event: event}] }

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func requireClean(t *testing.T, recs []captured) {
	t.Helper()
	for _, r := range recs {
		for _, text := range append([]string{r.msg}, flatten(r.attrs)...) {
			if strings.Contains(text, logMarker) {
				t.Fatalf("the log carries the marker: %+v", r)
			}
		}
	}
}

func flatten(m map[string]string) []string {
	out := make([]string, 0, 2*len(m))
	for k, v := range m {
		out = append(out, k, v)
	}
	return out
}

func only(t *testing.T, recs []captured, msg string) captured {
	t.Helper()
	var hits []captured
	for _, r := range recs {
		if r.msg == msg {
			hits = append(hits, r)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("%d records with the message %q among %+v", len(hits), msg, recs)
	}
	return hits[0]
}

const refusedMsg = "configuration file refused; the configuration in force stays"

func TestConfigRefusalLogCarriesTheReasonAndNeverTheError(t *testing.T) {
	w, logs := loggingWatcher(t)
	base := "listen: 127.0.0.1:0\ndata_dir: " + w.dataDir + "\n"
	for name, tc := range map[string]struct{ body, reason string }{
		"tag":              {base + "allow_direct_keys: !" + logMarker + " true\n", "wrong value type (line 3)"},
		"unknown top":      {base + logMarker + ": 1\n", "unknown field (line 3)"},
		"unknown nested":   {base + "admin:\n  " + logMarker + ": 1\n", "unknown field (line 4)"},
		"wrong type value": {base + "allow_direct_keys: " + logMarker + "\n", "wrong value type (line 3)"},
		"duplicate key":    {base + "proxy: direct\nproxy: " + logMarker + "\n", "duplicate key (line 4)"},
		"models":           {base + "models:\n  " + logMarker + ":\n    strategy: \"\"\n", "model table is invalid"},
		"policies":         {base + "policies:\n  " + logMarker + ":\n    base: " + logMarker + "\n    retry_budget: -1\n", "policy table is invalid"},
		"records":          {base + "records:\n  \"" + logMarker + " (line 99)\": 1\n", "records is invalid (line 4)"},
		"listen":           {"listen: " + logMarker + "\ndata_dir: " + w.dataDir + "\n", "listen is invalid"},
		"proxy":            {base + "proxy: \"http://user:" + logMarker + "@bad host:3128\"\n", "proxy is invalid"},
		"shutdown wait":    {base + "shutdown_wait: " + logMarker + "\n", "shutdown_wait is invalid"},
		"syntax":           {base + "records: [" + logMarker + "\n", "YAML syntax error"},

		"events_unknown_key": {base + "events:\n  " + logMarker + ": 1\n", "events is invalid (line 4)"},
	} {
		for _, reported := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s reported=%t", name, reported), func(t *testing.T) {
				putManagementFile(t, w.configPath, tc.body)
				logs.take()
				w.report = nil
				if reported {
					w.report = map[string]SourceResult{}
				}
				before := w.count(EventConfigRefused)
				w.reloadConfig(false)
				recs := logs.take()
				rec := only(t, recs, refusedMsg)
				if rec.level != slog.LevelError || !slices.Equal(keys(rec.attrs), []string{"file", "reason"}) {
					t.Fatalf("record %+v", rec)
				}
				if rec.attrs["reason"] != tc.reason || rec.attrs["file"] != w.configPath {
					t.Fatalf("record %+v, want reason %q", rec, tc.reason)
				}
				if reported {
					if got := w.report[w.configPath]; got.Result != "invalid" || got.Reason == nil || *got.Reason != rec.attrs["reason"] {
						t.Fatalf("the log and the result disagree: %+v", got)
					}
				}
				if w.count(EventConfigRefused) != before+1 {
					t.Fatal("the refusal was not counted once")
				}
				requireClean(t, recs)
			})
		}
	}

	t.Run("a retry stays quiet", func(t *testing.T) {
		putManagementFile(t, w.configPath, base+logMarker+": 1\n")
		logs.take()
		before := w.count(EventConfigRefused)
		w.reloadConfig(true)
		if recs := logs.take(); len(recs) != 0 || w.count(EventConfigRefused) != before {
			t.Fatalf("a retry logged %+v", recs)
		}
	})
	t.Run("a retry with unreadable or missing data stays quiet", func(t *testing.T) {
		logs.take()
		before := w.count(EventConfigRefused)
		missing := filepath.Join(w.dataDir, "gone.yaml")
		_, readErr := config.LoadForReload(missing, w.dataDir)
		putManagementFile(t, filepath.Join(w.dataDir, "other.yaml"), "listen: 127.0.0.1:0\ndata_dir: "+filepath.Join(w.dataDir, logMarker)+"\n")
		_, dirErr := config.Load(filepath.Join(w.dataDir, "other.yaml"))
		for _, err := range []error{readErr, dirErr} {
			w.configLoadFailed(missing, err, true)
		}
		if recs := logs.take(); len(recs) != 0 || w.count(EventConfigRefused) != before {
			t.Fatalf("a retry logged %+v", recs)
		}
	})
	t.Run("a restart request keeps its own record", func(t *testing.T) {
		putManagementFile(t, w.configPath, "listen: 127.0.0.1:0\ndata_dir: "+filepath.Join(w.dataDir, "elsewhere")+"\n")
		logs.take()
		w.reloadConfig(false)
		rec := only(t, logs.take(), refusedMsg)
		if !strings.Contains(rec.attrs["err"], "restart") || rec.attrs["reason"] != "" {
			t.Fatalf("record %+v", rec)
		}
	})
}

func TestConfigRefusalLogByErrorSource(t *testing.T) {
	w, logs := loggingWatcher(t)

	t.Run("a main file that cannot be read keeps its diagnostic", func(t *testing.T) {
		missing := filepath.Join(w.dataDir, "missing.yaml")
		_, err := config.LoadForReload(missing, w.dataDir)
		if !config.IsReadFailure(err) {
			t.Fatalf("not a read failure: %v", err)
		}
		w.report = map[string]SourceResult{}
		before := w.count(EventConfigRefused)
		w.configLoadFailed(missing, err, false)
		rec := only(t, logs.take(), refusedMsg)
		if got := w.report[missing]; got.Result != "failed" || got.Reason != nil {
			t.Fatalf("result %+v", got)
		}
		if !strings.Contains(rec.attrs["err"], missing) || rec.attrs["reason"] != "" || w.count(EventConfigRefused) != before+1 {
			t.Fatalf("record %+v", rec)
		}
	})

	t.Run("a data_dir that vanished is reported as a reason", func(t *testing.T) {
		gone := filepath.Join(w.dataDir, logMarker)
		path := filepath.Join(w.dataDir, "other.yaml")
		putManagementFile(t, path, "listen: 127.0.0.1:0\ndata_dir: "+gone+"\n")
		_, err := config.Load(path)
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) || config.IsReadFailure(err) {
			t.Fatalf("not a typed data_dir failure: %v", err)
		}
		w.report = map[string]SourceResult{}
		before := w.count(EventConfigRefused)
		w.configLoadFailed(path, err, false)
		recs := logs.take()
		rec := only(t, recs, refusedMsg)
		if got := w.report[path]; got.Result != "failed" || got.Reason != nil {
			t.Fatalf("result %+v", got)
		}
		if !slices.Equal(keys(rec.attrs), []string{"file", "reason"}) || rec.attrs["reason"] != "data_dir is invalid" || w.count(EventConfigRefused) != before+1 {
			t.Fatalf("record %+v", rec)
		}
		requireClean(t, recs)
	})
}

func TestAccountRefusalLogCarriesTheReasonAndNeverTheError(t *testing.T) {
	w, logs := loggingWatcher(t)
	for name, body := range map[string]string{
		"json syntax": `{"credential":"` + logMarker + `",`,
		"unknown key": `{"` + logMarker + `_FAKE_KEY":1}`,
		"wrong type":  `{"max_rpm":"` + logMarker + `"}`,
		"models":      `{"models":["` + logMarker + `","` + logMarker + `"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := config.AccountPath(w.dataDir, "bad")
			putManagementFile(t, path, body)
			for _, retry := range []bool{false, true} {
				logs.take()
				w.report = map[string]SourceResult{}
				before := w.count(EventAccountRefused)
				w.putAccount("bad", retry)
				recs := logs.take()
				msg, level, want := "account file refused; the version in force stays", slog.LevelError, before+1
				if retry {
					msg, level, want = "account file not usable on a retry", slog.LevelDebug, before
				}
				rec := only(t, recs, msg)
				if rec.level != level || !slices.Equal(keys(rec.attrs), []string{"file", "reason"}) || rec.attrs["reason"] != "account file is invalid" || rec.attrs["file"] != path {
					t.Fatalf("retry=%t record %+v", retry, rec)
				}
				if got := w.report[path]; got.Result != "invalid" || got.Reason == nil || *got.Reason != "account file is invalid" {
					t.Fatalf("retry=%t result %+v", retry, got)
				}
				if w.count(EventAccountRefused) != want {
					t.Fatalf("retry=%t counted %d, want %d", retry, w.count(EventAccountRefused), want)
				}
				requireClean(t, recs)
			}
		})
	}
}

func TestAccountFileProblemsThatAreNotParsingKeepTheirDiagnostics(t *testing.T) {
	w, logs := loggingWatcher(t)
	missing := config.AccountPath(w.dataDir, "gone")
	for _, retry := range []bool{false, true} {
		logs.take()
		w.report = map[string]SourceResult{}
		before := w.count(EventReadFailed)
		w.putAccount("gone", retry)
		msg, level, want := "could not read an account file; the version in force stays", slog.LevelError, before+1
		if retry {
			msg, level, want = "account file not usable on a retry", slog.LevelDebug, before
		}
		rec := only(t, logs.take(), msg)
		if rec.level != level || !strings.Contains(rec.attrs["err"], missing) || rec.attrs["reason"] != "" || w.count(EventReadFailed) != want {
			t.Fatalf("retry=%t record %+v", retry, rec)
		}
		if got := w.report[missing]; got.Result != "failed" || got.Reason != nil {
			t.Fatalf("retry=%t result %+v", retry, got)
		}
	}

	dir := config.AccountPath(w.dataDir, "folder")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	logs.take()
	w.putAccount("folder", false)
	rec := only(t, logs.take(), "ignoring an entry that is not an account file")
	if rec.level != slog.LevelDebug || !strings.Contains(rec.attrs["err"], "directory") || rec.attrs["file"] != dir {
		t.Fatalf("record %+v", rec)
	}
}

func TestUnreadableAccountFileKeepsItsDiagnostic(t *testing.T) {
	w, logs := loggingWatcher(t)
	path := config.AccountPath(w.dataDir, "locked")
	putManagementFile(t, path, "{}")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil { //nolint:gosec
		t.Skip("the file is readable despite its mode; running as root")
	}
	for _, retry := range []bool{false, true} {
		logs.take()
		w.report = map[string]SourceResult{}
		w.putAccount("locked", retry)
		recs := logs.take()
		if len(recs) != 1 || !strings.Contains(recs[0].attrs["err"], "permission denied") || recs[0].attrs["reason"] != "" {
			t.Fatalf("retry=%t records %+v", retry, recs)
		}
		if got := w.report[path]; got.Result != "failed" || got.Reason != nil {
			t.Fatalf("retry=%t result %+v", retry, got)
		}
	}
}
