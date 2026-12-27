package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const cfgHead = "listen: \"127.0.0.1:8317\"\ndata_dir: \"DIR\"\n"

func cfgFile(t *testing.T, src string) (path, dir string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(src, "DIR", dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func cfgOK(t *testing.T, src string) Config {
	t.Helper()
	path, _ := cfgFile(t, src)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func cfgErr(t *testing.T, src string) (path, msg string) {
	t.Helper()
	path, _ = cfgFile(t, src)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load: no error")
	}
	return path, err.Error()
}

func cfgHas(t *testing.T, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Errorf("error %q lacks %q", msg, w)
		}
	}
}

func cfgIDs(c Config) []string {
	ids := make([]string, 0, len(c.Plugins))
	for _, p := range c.Plugins {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestCfgLoadFull(t *testing.T) {
	src := cfgHead + `allow_direct_keys: true
forward_all_headers: true
plugins:
  - id: plugin-a
  - id: static-keys
    config:
      keys:
        - id: lab
          key: "sk-test-not-a-real-key"
          tags: {team: "x"}
  - id: plugin-b
  - id: plugin-c
    config: {}
`
	path, dir := cfgFile(t, src)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Listen != "127.0.0.1:8317" {
		t.Errorf("Listen = %q", c.Listen)
	}
	if c.DataDir != dir {
		t.Errorf("DataDir = %q, want %q", c.DataDir, dir)
	}
	if want := (engine.Options{AllowDirectKeys: true, ForwardAllHeaders: true, DetailLimit: engine.DefaultDetailLimit}); !reflect.DeepEqual(c.Options, want) {
		t.Errorf("Options = %+v, want %+v", c.Options, want)
	}
	if got, want := cfgIDs(c), []string{"plugin-a", "static-keys", "plugin-b", "plugin-c"}; !slices.Equal(got, want) {
		t.Errorf("plugin IDs = %q, want %q (the order of the file)", got, want)
	}

	const want = `{"keys":[{"id":"lab","key":"sk-test-not-a-real-key","tags":{"team":"x"}}]}`
	if got := string(c.Plugins[1].Config); got != want {
		t.Errorf("static-keys config = %s, want %s", got, want)
	}
}

func TestCfgDecodeErrors(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		wants []string
	}{
		{"unknown top-level field, outbound proxy", cfgHead + "proxy_url: \"http://127.0.0.1:1\"\n", []string{"line 3", "proxy_url"}},
		{"unknown top-level field, typo", cfgHead + "forward_all_header: true\n", []string{"line 3", "forward_all_header"}},
		{"enabled in a plugin entry", cfgHead + "plugins:\n  - id: some-plugin\n    enabled: false\n", []string{"line 5", "enabled"}},
		{"unknown field in a plugin entry", cfgHead + "plugins:\n  - id: some-plugin\n    conf: {}\n", []string{"line 5", "conf"}},
		{"two documents", cfgHead + "---\n" + cfgHead, []string{"more than one YAML document"}},
		{"empty file", "", []string{"no YAML document"}},
		{"only comments", "# listen: \":8317\"\n# data_dir: \"/x\"\n", []string{"no YAML document"}},
		{"listen twice", cfgHead + "listen: \":9\"\n", []string{"line 3", "already defined at line 1"}},
		{"id twice in an entry", cfgHead + "plugins:\n  - id: a\n    id: b\n", []string{"line 5", "already defined at line 4"}},
		{"plugins is not a list", cfgHead + "plugins: some-plugin\n", []string{"line 3"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, tc.src)
			cfgHas(t, msg, append([]string{path}, tc.wants...)...)
		})
	}
}

func TestCfgEmptyPluginEntry(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		wants []string
	}{
		{"bare dash after an entry", cfgHead + "plugins:\n  - id: a\n  -\n  - id: b\n", []string{"plugins[1]", "line 5"}},
		{"tilde", cfgHead + "plugins:\n  - id: a\n  - ~\n  - id: b\n", []string{"plugins[1]", "line 5"}},
		{"null", cfgHead + "plugins:\n  - id: a\n  - null\n  - id: b\n", []string{"plugins[1]", "line 5"}},
		{"bare dash first", cfgHead + "plugins:\n  -\n  - id: a\n", []string{"plugins[0]", "line 4"}},
		{"bare dash last", cfgHead + "plugins:\n  - id: a\n  -\n", []string{"plugins[1]", "line 5"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, tc.src)
			cfgHas(t, msg, append([]string{path}, tc.wants...)...)
		})
	}

	if got := cfgOK(t, cfgHead+"plugins:\n").Plugins; len(got) != 0 {
		t.Errorf("Plugins = %v, want none", got)
	}
}

func TestCfgListenAndDataDirRequired(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"no listen", "data_dir: \"DIR\"\n", "listen is required"},
		{"no data_dir", "listen: \":8317\"\n", "data_dir is required"},
		{"empty data_dir", "listen: \":8317\"\ndata_dir: \"\"\n", "data_dir is required"},
		{"listen without a colon", "listen: \"8317\"\ndata_dir: \"DIR\"\n", `listen "8317"`},
		{"listen with an empty port", "listen: \"localhost:\"\ndata_dir: \"DIR\"\n", "the port is empty"},
		{"listen with every interface", "listen: \":8317\"\ndata_dir: \"DIR\"\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantErr == "" {
				if c := cfgOK(t, tc.src); c.Listen != ":8317" {
					t.Errorf("Listen = %q", c.Listen)
				}
				return
			}
			path, msg := cfgErr(t, tc.src)
			cfgHas(t, msg, path, tc.wantErr)
		})
	}
}

func TestCfgSwitches(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  engine.Options
	}{
		{"neither written", "", engine.Options{DetailLimit: engine.DefaultDetailLimit}},
		{"allow_direct_keys", "allow_direct_keys: true\n", engine.Options{AllowDirectKeys: true, DetailLimit: engine.DefaultDetailLimit}},
		{"forward_all_headers", "forward_all_headers: true\n", engine.Options{ForwardAllHeaders: true, DetailLimit: engine.DefaultDetailLimit}},
		{"expose_account_header", "expose_account_header: true\n", engine.Options{ExposeAccountHeader: true, DetailLimit: engine.DefaultDetailLimit}},
		{"both false", "allow_direct_keys: false\nforward_all_headers: false\n", engine.Options{DetailLimit: engine.DefaultDetailLimit}},

		{"allow_memory_only_state", "allow_memory_only_state: true\n", engine.Options{AllowMemoryOnlyState: true, DetailLimit: engine.DefaultDetailLimit}},
		{"allow_memory_only_state false", "allow_memory_only_state: false\n", engine.Options{DetailLimit: engine.DefaultDetailLimit}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfgOK(t, cfgHead+tc.extra).Options; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Options = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCfgPluginIDsAreNotChecked(t *testing.T) {
	c := cfgOK(t, cfgHead+"plugins:\n  - id: some-plugin\n  - id: some-plugin\n  - id: \"\"\n")
	if got, want := cfgIDs(c), []string{"some-plugin", "some-plugin", ""}; !slices.Equal(got, want) {
		t.Errorf("plugin IDs = %q, want %q", got, want)
	}
	if got := cfgOK(t, cfgHead).Plugins; len(got) != 0 {
		t.Errorf("Plugins = %v, want none", got)
	}
}

func TestCfgReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load: no error")
	}
	cfgHas(t, err.Error(), path)
}

func TestCfgSourceHash(t *testing.T) {
	const (
		src     = "listen: \":8317\"\ndata_dir: \"/\"\n"
		srcHash = "c73c46fa71e4f15189fc04f1d749a85dc1b1dd4705865a7796b8e66fdda8323e"

		commented     = src + "# a comment\n"
		commentedHash = "79499789b2b4b2fc19859080d9bf455f80fd13616394a171aa21e3f15d7610bd"
	)
	for _, tc := range []struct{ name, src, want string }{
		{"plain", src, srcHash},
		{"commented", commented, commentedHash},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if c.SourceHash != tc.want {
				t.Errorf("SourceHash = %s, want %s", c.SourceHash, tc.want)
			}
		})
	}
}

func TestCfgShutdownWait(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       time.Duration
	}{
		{"not written", "", 15 * time.Minute},
		{"null, as the switches are", "shutdown_wait:\n", 15 * time.Minute},
		{"seconds", "shutdown_wait: 90s\n", 90 * time.Second},
		{"minutes and seconds", "shutdown_wait: 1m30s\n", 90 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfgOK(t, cfgHead+tc.line).ShutdownWait; got != tc.want {
				t.Errorf("ShutdownWait = %v, want %v", got, tc.want)
			}
		})
	}

	for _, tc := range []struct{ name, line, secret string }{
		{"zero", "shutdown_wait: 0\n", ""},
		{"negative", "shutdown_wait: -1s\n", "-1s"},
		{"not a duration", "shutdown_wait: abc\n", "abc"},
		{"no unit", "shutdown_wait: 90\n", ""},
		{"written empty", "shutdown_wait: \"\"\n", ""},
		{"a key pasted in", "shutdown_wait: sk-test-not-a-real-key\n", "sk-test-not-a-real-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+tc.line)
			cfgHas(t, msg, path, `shutdown_wait must be a positive duration such as "15m" or "90s"`)
			if tc.secret != "" && strings.Contains(msg, tc.secret) {
				t.Errorf("error %q holds the value %q", msg, tc.secret)
			}
		})
	}
}
