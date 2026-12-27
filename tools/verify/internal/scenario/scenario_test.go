package scenario

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/gateway"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/load"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/report"
)

func TestApplicabilityFollowsEachScene(t *testing.T) {
	want := map[string][]string{
		"demo":             {"account_concurrency", "project_concurrency", "experiment_no_full", "cooldown_once_per_batch", "scripted_faults"},
		"smoke":            {"account_concurrency", "account_rpm_upstream", "account_rpm_admitted", "project_concurrency", "deadline_bound", "experiment_no_full", "account_scope", "cooldown_once_per_batch", "shutdown_drain"},
		"controls":         {"account_concurrency", "project_concurrency", "deadline_bound", "experiment_no_full", "account_scope", "scripted_faults"},
		"rpm-continuation": {"account_concurrency", "account_rpm_upstream", "account_rpm_admitted", "scripted_faults"},
		"stall":            {"deadline_bound", "experiment_no_full", "account_scope", "cooldown_once_per_batch", "experiment_stalled", "scripted_faults"},
		"stall-short":      {"experiment_no_full", "account_scope", "experiment_stalled", "scripted_faults"},
		"held":             {},
		"tier":             {"account_concurrency", "account_rpm_upstream", "account_rpm_admitted", "project_concurrency", "experiment_no_full", "account_scope", "cooldown_once_per_batch", "experiment_stalled", "shutdown_drain", "scripted_faults"},
	}
	always := []string{"no_outbound", "no_lost_calls", "reason_codes_readable", "failures_explained", "healthy_success", "hold_and_keepalive"}
	for _, ingress := range []string{load.IngressChat, load.IngressMessages, load.IngressResponses} {
		for _, name := range Names() {
			sc, err := Get(name, ingress, 0, 0, "multi")
			if err != nil {
				t.Fatal(err)
			}
			if err := report.Validate(sc.Name, sc.Expect, sc.Reproduce, sc.Inapplicable); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got := sc.Applicable()
			on := map[string]bool{}
			for _, n := range append(append([]string{}, always...), want[name]...) {
				on[n] = true
			}
			if name == "rpm-continuation" {
				on["healthy_success"] = false
			}
			for _, n := range check.Judges {
				if got[n] != on[n] {
					t.Errorf("%s/%s: %s applicable=%v, want %v", name, ingress, n, got[n], on[n])
				}
			}
		}
	}
}

func TestApplicabilityReadsOverridesAndFaultModes(t *testing.T) {
	sc := Held(load.IngressChat, 10)
	if sc.Applicable()["experiment_no_full"] || sc.Applicable()["cooldown_once_per_batch"] {
		t.Fatal("held scene already applicable")
	}
	sc.Jobs[0].Policy = "experiment"
	if !sc.Applicable()["experiment_no_full"] {
		t.Fatal("a job policy override was ignored")
	}
	sc = Held(load.IngressChat, 10)
	sc.Steps = []Step{{At: time.Second, Kind: "set", Accounts: []string{"h1"}, Mode: fakeup.Mode{P429: 0.1}}}
	if !sc.Applicable()["cooldown_once_per_batch"] {
		t.Fatal("a random 429 step was ignored")
	}
	sc = Held(load.IngressChat, 10)
	sc.Upstream.Kind = fakeup.KindRate429
	if !sc.Applicable()["cooldown_once_per_batch"] {
		t.Fatal("a fixed 429 base mode was ignored")
	}
	sc = Held(load.IngressChat, 10)
	sc.Models = []gateway.Model{{Name: poolModel, Policy: "experiment"}}
	if !sc.Applicable()["experiment_no_full"] {
		t.Fatal("a model policy was ignored")
	}
}

func TestInputCarriesTheDeclaredEvidence(t *testing.T) {
	in := Stall(load.IngressChat).Input()
	var scoped, bounded check.ProjectLimit
	for _, p := range in.Projects {
		switch p.Name {
		case "scoped":
			scoped = p
		case "bounded":
			bounded = p
		}
	}
	if !scoped.Experiment || !scoped.ExpectStalled || scoped.Stall != 150*time.Second || len(scoped.Accounts) != 2 {
		t.Fatalf("scoped %+v", scoped)
	}
	if bounded.Deadline != 90*time.Second || bounded.ExpectStalled {
		t.Fatalf("bounded %+v", bounded)
	}
	if !in.MultiBatch || len(in.Cooldowns) != 2 || len(in.Allow) != 1 || in.DeadlineStages[0] != "round" {
		t.Fatalf("declared evidence %+v", in)
	}
	c := Controls(load.IngressResponses).Input()
	if len(c.Witnesses) != 9 || len(c.ProjectWitnesses) != 1 || len(c.Cohorts) != 1 || len(c.ErrorShapes) != 2 || len(c.KillWitnesses) != 2 || len(c.Inventory) != 2 {
		t.Fatalf("controls evidence %+v", c)
	}
	if len(c.Steps) != 10 || c.Steps[6].Kind != "kill" || c.Steps[6].At != 4*time.Second || c.ShutdownLimit != time.Minute {
		t.Fatalf("controls steps %+v limit %s", c.Steps, c.ShutdownLimit)
	}
	for _, j := range c.Jobs {
		if j.Ingress != load.IngressResponses || j.Policy == "" {
			t.Fatalf("job %+v lost its ingress or policy", j)
		}
	}
}

func TestModesFollowTheStepsTheFakeUpstreamApplies(t *testing.T) {
	sc := Demo("chat")
	base := fakeup.Mode{TTFT: 400 * time.Millisecond, Gap: 60 * time.Millisecond, Chunks: 20, P5xx: 0.01}
	rate := base
	rate.Kind, rate.RetryAfter, rate.P5xx = fakeup.KindRate429, 15, 0
	modes := sc.Modes()
	if want := []check.ModeStep{{Mode: base}, {At: 15 * time.Second, Mode: rate}, {At: 60 * time.Second, Mode: base}}; !slices.Equal(modes["a1"], want) {
		t.Fatalf("a1 %+v\nwant %+v", modes["a1"], want)
	}
	dead := fakeup.Mode{Kind: fakeup.KindDead, TTFT: base.TTFT, Gap: base.Gap, Chunks: base.Chunks}
	if want := []check.ModeStep{{Mode: base}, {At: 45 * time.Second, Mode: dead}}; !slices.Equal(modes["a6"], want) {
		t.Fatalf("a6 %+v", modes["a6"])
	}
	if len(modes) != 8 || len(modes["a3"]) != 1 {
		t.Fatalf("%d accounts, a3 %+v", len(modes), modes["a3"])
	}
	in := sc.Input()
	if in.Seed != sc.Seed || !slices.Equal(in.Modes["a1"], modes["a1"]) {
		t.Fatalf("input seed %d modes %+v", in.Seed, in.Modes["a1"])
	}
	held := Held("chat", 3).Modes()["h1"]
	if want := (fakeup.Mode{TTFT: 45 * time.Second, Gap: 20 * time.Millisecond, Chunks: 10}); len(held) != 1 || held[0].Mode != want {
		t.Fatalf("held %+v", held)
	}
	bare := Demo("chat")
	bare.Upstream = fakeup.Mode{}
	if got := bare.Modes()["a3"][0].Mode; got.Chunks != 20 {
		t.Fatalf("the fake upstream's default of 20 chunks is missing: %+v", got)
	}
}

func TestJobNamesFitTheMarker(t *testing.T) {
	name := regexp.MustCompile(`^[a-z0-9-]+$`)
	for _, n := range Names() {
		sc, _ := Get(n, load.IngressChat, 0, 0, "multi")
		for _, j := range sc.Jobs {
			if !name.MatchString(j.Name) {
				t.Errorf("%s: job %q cannot be carried by the marker", n, j.Name)
			}
		}
	}
}

func TestRebuildAcceptsOnlyTheCanonicalScene(t *testing.T) {
	for _, sc := range []Scenario{Controls(load.IngressMessages), Held(load.IngressChat, 200), Tier(load.IngressChat, 10, 5*time.Minute, "multi"), RPMContinuation()} {
		raw, err := Canonical(sc)
		if err != nil {
			t.Fatal(err)
		}
		var stored Scenario
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		again, err := Rebuild(stored)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := Canonical(again); !bytes.Equal(b, raw) {
			t.Fatalf("%s did not rebuild byte for byte: %v", sc.Name, err)
		}
	}
	relabelled := Held(load.IngressChat, 200)
	relabelled.Ingress = load.IngressResponses
	again, err := Rebuild(relabelled)
	a, _ := Canonical(again)
	b, _ := Canonical(relabelled)
	if err == nil && bytes.Equal(a, b) {
		t.Fatal("a chat scene relabelled as responses rebuilt to the same bytes")
	}
	if _, err := Rebuild(Scenario{Name: "demo", Ingress: "grpc"}); err == nil {
		t.Fatal("an unknown ingress was rebuilt")
	}
}
