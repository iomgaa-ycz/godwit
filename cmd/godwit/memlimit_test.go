package main

import (
	"context"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestServeSetsTheDefaultMemoryLimitUnlessGOMEMLIMITIsSet(t *testing.T) {
	restoreDefaultLogger(t)
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	want, _ := memoryLimit(cgroupMemoryMax("/proc/self/cgroup", "/sys/fs/cgroup"))
	for _, tc := range []struct {
		env  string
		want int64
	}{{"", want}, {"3GiB", math.MaxInt64}, {"off", math.MaxInt64}} {
		t.Setenv("GOMEMLIMIT", tc.env)
		debug.SetMemoryLimit(math.MaxInt64)
		if code := serveCLI(context.Background(), []string{"-config", missing}, io.Discard); code != exitFailure {
			t.Fatalf("GOMEMLIMIT=%q: exit %d", tc.env, code)
		}
		if got := debug.SetMemoryLimit(-1); got != tc.want {
			t.Fatalf("GOMEMLIMIT=%q: limit %d, want %d", tc.env, got, tc.want)
		}
	}
}

func TestTheMemoryLimitStaysBelowTheCgroupLimit(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("cg/a/memory.max", "1073741824\n")
	write("cg/b/memory.max", "max\n")
	write("cg/c/memory.max", "8589934592\n")
	write("cg/memory.max", "1000000000\n")
	for _, tc := range []struct {
		self   string
		limit  int64
		source string
	}{
		{"0::/a\n", 1073741824 / 10 * 9, "cgroup"},
		{"0::/b\n", defaultMemoryLimit, "default"},
		{"0::/c\n", defaultMemoryLimit, "default"},
		{"0::/\n", 1000000000 / 10 * 9, "cgroup"},
		{"0::/missing\n", defaultMemoryLimit, "default"},
		{"12:memory:/a\n", defaultMemoryLimit, "default"},
		{"", defaultMemoryLimit, "default"},
	} {
		write("self", tc.self)
		limit, source := memoryLimit(cgroupMemoryMax(filepath.Join(root, "self"), filepath.Join(root, "cg")))
		if limit != tc.limit || source != tc.source {
			t.Fatalf("%q: limit %d from %s, want %d from %s", tc.self, limit, source, tc.limit, tc.source)
		}
	}
	if limit, source := memoryLimit(cgroupMemoryMax(filepath.Join(root, "none"), root)); limit != defaultMemoryLimit || source != "default" {
		t.Fatalf("without a cgroup file: %d from %s", limit, source)
	}
}

func TestTheStartupRecordNamesTheMemoryLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(1 << 30)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	want, source := memoryLimit(cgroupMemoryMax("/proc/self/cgroup", "/sys/fs/cgroup"))
	for _, tc := range []struct {
		env, source string
		limit       int64
	}{{"1GiB", "GOMEMLIMIT", 1 << 30}, {"", source, want}} {
		t.Setenv("GOMEMLIMIT", tc.env)
		u, _ := upstream(t, nil)
		d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(u.URL)})
		r := start(t, d.config)
		r.started(t)
		line := r.logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" })
		if gjson.Get(line, "memory_limit").Int() != tc.limit || gjson.Get(line, "memory_limit_source").Str != tc.source {
			t.Fatalf("GOMEMLIMIT=%q: start-up record %s, want memory_limit %d from %s", tc.env, line, tc.limit, tc.source)
		}
		if err := r.stop(t, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
}
