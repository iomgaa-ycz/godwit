package config

import (
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestRecordsDetailLimitAccepted(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want int
	}{
		{"not written", "", engine.DefaultDetailLimit},
		{"empty mapping", "records: {}\n", engine.DefaultDetailLimit},
		{"mapping with a comment", "records: {} # nothing to keep\n", engine.DefaultDetailLimit},
		{"lowest", "records:\n  detail_limit: 2\n", 2},
		{"default written", "records:\n  detail_limit: 64\n", 64},
		{"highest", "records:\n  detail_limit: 96\n", 96},
		{"middle", "records: {detail_limit: 48}\n", 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfgOK(t, cfgHead+tc.src).Options.DetailLimit; got != tc.want {
				t.Errorf("DetailLimit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRecordsDetailLimitRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		src   string
		wants []string
	}{
		{"records null", "records: null\n", []string{"line 3", "records"}},
		{"records tilde", "records: ~\n", []string{"line 3", "records"}},
		{"records empty", "records:\n", []string{"line 3", "records"}},
		{"records a scalar", "records: 64\n", []string{"line 3", "mapping"}},
		{"records a sequence", "records: [64]\n", []string{"line 3", "mapping"}},
		{"detail null", "records:\n  detail_limit: null\n", []string{"line 4", "detail_limit"}},
		{"detail tilde", "records:\n  detail_limit: ~\n", []string{"line 4", "detail_limit"}},
		{"detail empty", "records:\n  detail_limit:\n", []string{"line 4", "detail_limit"}},
		{"detail zero", "records:\n  detail_limit: 0\n", []string{"line 4", "even number from 2 to 96"}},
		{"detail negative", "records:\n  detail_limit: -2\n", []string{"line 4", "even number from 2 to 96"}},
		{"detail one", "records:\n  detail_limit: 1\n", []string{"line 4", "even number from 2 to 96"}},
		{"detail odd", "records:\n  detail_limit: 63\n", []string{"line 4", "even number from 2 to 96"}},
		{"detail above the range", "records:\n  detail_limit: 98\n", []string{"line 4", "even number from 2 to 96"}},
		{"detail a whole float", "records:\n  detail_limit: 64.0\n", []string{"line 4", "whole number"}},
		{"detail a float", "records:\n  detail_limit: 64.5\n", []string{"line 4", "whole number"}},
		{"detail a string", "records:\n  detail_limit: \"64\"\n", []string{"line 4", "whole number"}},
		{"detail a boolean", "records:\n  detail_limit: true\n", []string{"line 4", "whole number"}},
		{"detail a sequence", "records:\n  detail_limit: [64]\n", []string{"line 4", "whole number"}},
		{"detail a mapping", "records:\n  detail_limit: {n: 64}\n", []string{"line 4", "whole number"}},
		{"detail too large for an int", "records:\n  detail_limit: 99999999999999999999\n", []string{"line 4", "whole number"}},
		{"detail in the old octal notation", "records:\n  detail_limit: 064\n", []string{"line 4", "whole number"}},
		{"detail with a plus sign", "records:\n  detail_limit: +64\n", []string{"line 4", "whole number"}},
		{"detail in hexadecimal", "records:\n  detail_limit: 0x40\n", []string{"line 4", "whole number"}},
		{"unknown field", "records:\n  limit: 64\n", []string{"line 4", "unknown field"}},
		{"detail twice", "records:\n  detail_limit: 64\n  detail_limit: 64\n", []string{"line 5", "twice"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+tc.src)
			cfgHas(t, msg, append([]string{path}, tc.wants...)...)
		})
	}
}

func TestRecordsDetailLimitReloadUsesTheSameRules(t *testing.T) {
	path, dir := cfgFile(t, cfgHead+"records:\n  detail_limit: 2\n")
	c, err := LoadForReload(path, dir)
	if err != nil {
		t.Fatalf("LoadForReload: %v", err)
	}
	if c.Options.DetailLimit != 2 {
		t.Fatalf("DetailLimit = %d, want 2", c.Options.DetailLimit)
	}
	bad, badDir := cfgFile(t, cfgHead+"records:\n  detail_limit: 3\n")
	if _, err := LoadForReload(bad, badDir); err == nil {
		t.Fatal("LoadForReload took an odd detail limit")
	}
	missing, missingDir := cfgFile(t, cfgHead+"records:\n")
	if _, err := LoadForReload(missing, missingDir); err == nil || !strings.Contains(err.Error(), "records") {
		t.Fatalf("LoadForReload took an empty records section: %v", err)
	}
}
