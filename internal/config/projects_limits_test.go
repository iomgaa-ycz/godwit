package config

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestProjectLimitsRefuseBadValues(t *testing.T) {
	const evalThen = "projects:\n  eval:\n"
	for _, tc := range []struct {
		name, yaml, want, reason string
	}{
		{"negative", evalThen + "    max_concurrency: -1\n", "projects.eval: max_concurrency is -1, it must be from 0 (no limit) to 1000", "projects is invalid (line 5)"},
		{"over the ceiling", evalThen + "    max_concurrency: 1001\n", "projects.eval: max_concurrency is 1001, it must be from 0 (no limit) to 1000", "projects is invalid (line 5)"},
		{"queue limit over the ceiling", evalThen + "    max_concurrency: 1\n    queue_limit: 10001\n", "projects.eval: queue_limit is 10001, it must be from 0 (no limit) to 10000", "projects is invalid (line 6)"},
		{"queue wait over the ceiling", evalThen + "    max_concurrency: 1\n    queue_wait: 3601\n", "projects.eval: queue_wait is 3601, it must be from 0 (no limit) to 3600", "projects is invalid (line 6)"},
		{"a duration", evalThen + "    queue_wait: \"10m\"\n", "projects.eval.queue_wait (line 5) must be a whole number", "projects is invalid (line 5)"},
		{"a fraction", evalThen + "    queue_wait: 1.5\n", "projects.eval.queue_wait (line 5) must be a whole number", "projects is invalid (line 5)"},
		{"a quoted number", evalThen + "    max_concurrency: \"4\"\n", "projects.eval.max_concurrency (line 5) must be a whole number", "projects is invalid (line 5)"},
		{"a list", evalThen + "    max_concurrency: [4]\n", "projects.eval.max_concurrency (line 5) must be a whole number", "projects is invalid (line 5)"},
		{"null", evalThen + "    queue_limit: ~\n", "projects.eval.queue_limit (line 5) is empty; delete the line to leave it unset", "projects is invalid (line 5)"},
		{"a queue without a limit", evalThen + "    queue_limit: 5\n", "projects.eval: queue_limit needs max_concurrency above 0", "projects is invalid (line 5)"},
		{"a wait with a zero limit", evalThen + "    queue_wait: 60\n    max_concurrency: 0\n", "projects.eval: queue_wait needs max_concurrency above 0", "projects is invalid (line 5)"},
		{"written twice", evalThen + "    max_concurrency: 1\n    max_concurrency: 2\n", "projects.eval: max_concurrency is written twice (line 6)", "projects is invalid (line 6)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path, err := loadProjects(t, tc.yaml)
			if err == nil {
				t.Fatal("the file loaded")
			}
			if want := "config file " + path + ": " + tc.want; err.Error() != want {
				t.Fatalf("error %q, want %q", err.Error(), want)
			}
			if got := Reason(err); got != tc.reason {
				t.Fatalf("reason %q, want %q", got, tc.reason)
			}
		})
	}
}

func TestProjectLimitsReadGoodValues(t *testing.T) {
	const evalThen = "projects:\n  eval:\n"
	for _, tc := range []struct {
		name, yaml string
		want       engine.Project
	}{
		{"zero limit", evalThen + "    max_concurrency: 0\n", engine.Project{Written: engine.LimitFields{MaxConcurrency: true}}},
		{"zeros everywhere", evalThen + "    max_concurrency: 0\n    queue_limit: 0\n    queue_wait: 0\n", engine.Project{Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true, QueueWait: true}}},
		{"all three", evalThen + "    max_concurrency: 40\n    queue_limit: 200\n    queue_wait: 600\n", engine.Project{Limits: admission.Limits{MaxConcurrency: 40, QueueLimit: 200, QueueWait: 600 * time.Second}, Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true, QueueWait: true}}},
		{"the ceilings next to a policy", evalThen + "    policy: standard\n    max_concurrency: 1000\n    queue_limit: 10000\n    queue_wait: 3600\n", engine.Project{Policy: "standard", Limits: admission.Limits{MaxConcurrency: 1000, QueueLimit: 10000, QueueWait: time.Hour}, Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true, QueueWait: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, err := loadProjects(t, tc.yaml)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := cfg.Options.Projects["eval"]
			if !ok || got.Policy != tc.want.Policy || got.Limits != tc.want.Limits || got.Written != tc.want.Written {
				t.Fatalf("project %+v, want %+v", got, tc.want)
			}
		})
	}
}
