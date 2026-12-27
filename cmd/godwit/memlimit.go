package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
)

const defaultMemoryLimit int64 = 1600 << 20

func applyMemoryLimit() (int64, string) {
	if os.Getenv("GOMEMLIMIT") != "" {
		return debug.SetMemoryLimit(-1), "GOMEMLIMIT"
	}
	limit, source := memoryLimit(cgroupMemoryMax("/proc/self/cgroup", "/sys/fs/cgroup"))
	debug.SetMemoryLimit(limit)
	return limit, source
}

func memoryLimit(cgroup int64) (int64, string) {
	if cgroup > 0 && cgroup/10*9 < defaultMemoryLimit {
		return cgroup / 10 * 9, "cgroup"
	}
	return defaultMemoryLimit, "default"
}

func cgroupMemoryMax(self, root string) int64 {
	b, err := os.ReadFile(self) //nolint:gosec
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(b)) {
		path, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		v, err := os.ReadFile(filepath.Join(root, path, "memory.max")) //nolint:gosec
		if err != nil {
			return 0
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(v)), 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	return 0
}
