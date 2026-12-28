package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const loadMarker = "ZQX7"

type loadCase struct {
	name    string
	records int
	set     func(t *testing.T) (config, wantErr string)
}

func TestStartupLoadErrorsNameCategoryAndPlaceNeverContent(t *testing.T) {
	for _, tc := range []loadCase{
		{"configuration syntax", 1, func(t *testing.T) (string, string) {
			d := deploy(t, "127.0.0.1:0", allPlugins, nil)
			write(t, d.config, "listen: 127.0.0.1:0\ndata_dir: "+d.dir+"\nrecords: ["+loadMarker+"\n")
			return d.config, "load configuration " + d.config + ": YAML syntax error"
		}},
		{"configuration unknown field", 1, func(t *testing.T) (string, string) {
			d := deploy(t, "127.0.0.1:0", allPlugins, nil)
			write(t, d.config, "listen: 127.0.0.1:0\ndata_dir: "+d.dir+"\n"+loadMarker+": 1\n")
			return d.config, "load configuration " + d.config + ": unknown field (line 3)"
		}},
		{"configuration data_dir that is not there", 1, func(t *testing.T) (string, string) {
			d := deploy(t, "127.0.0.1:0", allPlugins, nil)
			write(t, d.config, "listen: 127.0.0.1:0\ndata_dir: "+filepath.Join(d.dir, loadMarker)+"\n")
			return d.config, "load configuration " + d.config + ": data_dir is invalid"
		}},
		{"account JSON", 3, func(t *testing.T) (string, string) {
			d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": `{"` + loadMarker + `_FAKE_KEY":1}`})
			return d.config, "load accounts " + filepath.Join(d.accounts, "a.json") + ": account file is invalid"
		}},
		{"account semantics", 3, func(t *testing.T) (string, string) {
			d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": `{"models":["` + loadMarker + `","` + loadMarker + `"]}`})
			return d.config, "load accounts " + filepath.Join(d.accounts, "a.json") + ": account file is invalid"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, want := tc.set(t)
			requireStartupFailure(t, config, want, tc.records, false)
		})
	}
}

func requireStartupFailure(t *testing.T, config, want string, records int, ioFailure bool) {
	t.Helper()
	restoreDefaultLogger(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := run(ctx, config, (&logBuf{}).logger(), io.Discard)
	if err == nil || err.Error() != want {
		t.Fatalf("run returned %v, want %q", err, want)
	}
	if pathErr := (*fs.PathError)(nil); ioFailure && !errors.As(err, &pathErr) {
		t.Fatalf("run returned %v, which lost its file system error", err)
	}
	var stderr bytes.Buffer
	if status := cli(ctx, []string{"serve", "-config", config}, io.Discard, &stderr); status != 1 {
		t.Fatalf("status %d, want 1\nstderr: %s", status, &stderr)
	}
	requireFailureRecord(t, stderr.String(), want, records)
}

func requireFailureRecord(t *testing.T, stderr, want string, records int) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != records {
		t.Fatalf("%d records, want %d:\n%s", len(lines), records, stderr)
	}
	var rec map[string]string
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rec); err != nil {
		t.Fatal(err)
	}
	var names []string
	for k := range rec {
		names = append(names, k)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"err", "level", "msg", "time"}) || rec["level"] != "ERROR" || rec["msg"] != "godwit failed" || rec["err"] != want {
		t.Fatalf("record %v, want err %q", rec, want)
	}
	if _, err := time.Parse(time.RFC3339Nano, rec["time"]); err != nil {
		t.Fatalf("time %q: %v", rec["time"], err)
	}
	if strings.Contains(stderr, loadMarker) {
		t.Fatalf("the output carries the marker:\n%s", stderr)
	}
}

func TestStartupFileDiagnosticsStayAsTheyWereOnBothEntrances(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	requireStartupFailure(t, missing, "load configuration: config file "+missing+": read: open "+missing+": no such file or directory", 1, true)

	t.Run("empty account file", func(t *testing.T) {
		d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": ""})
		account := filepath.Join(d.accounts, "a.json")
		requireStartupFailure(t, d.config, "load accounts: account file "+account+": the file is empty", 3, false)
	})

	t.Run("dangling account file", func(t *testing.T) {
		d := deploy(t, "127.0.0.1:0", allPlugins, nil)
		account := filepath.Join(d.accounts, "a.json")
		if err := os.Symlink(filepath.Join(d.dir, "nowhere.json"), account); err != nil {
			t.Skip("symbolic links are not available:", err)
		}
		requireStartupFailure(t, d.config, "load accounts: stat account file: stat "+account+": no such file or directory", 3, true)
	})

	t.Run("unreadable account file", func(t *testing.T) {
		d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": "{}"})
		account := filepath.Join(d.accounts, "a.json")
		if err := os.Chmod(account, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(account); err == nil { //nolint:gosec
			t.Skip("the file is readable despite its mode; running as root")
		}
		requireStartupFailure(t, d.config, "load accounts: read account file: open "+account+": permission denied", 3, true)
	})

	t.Run("missing accounts directory", func(t *testing.T) {
		d := deploy(t, "127.0.0.1:0", allPlugins, nil)
		if err := os.Remove(d.accounts); err != nil {
			t.Fatal(err)
		}
		requireStartupFailure(t, d.config, "load accounts: read accounts directory: open "+d.accounts+": no such file or directory", 3, true)
	})

	t.Run("unreadable accounts directory", func(t *testing.T) {
		d := deploy(t, "127.0.0.1:0", allPlugins, nil)
		if err := os.Chmod(d.accounts, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(d.accounts, 0o700) }) //nolint:gosec
		if _, err := os.ReadDir(d.accounts); err == nil {
			t.Skip("the directory is readable despite its mode; running as root")
		}
		requireStartupFailure(t, d.config, "load accounts: read accounts directory: open "+d.accounts+": permission denied", 3, true)
	})
}
