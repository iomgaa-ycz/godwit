package admin

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type registration struct {
	stage   contract.WaitStage
	project string
}

func TestStatusAndTheRunningListAgreeOnOneSetOfRegistrations(t *testing.T) {
	attempting := func(project string) registration { return registration{project: project} }
	waiting := func(stage contract.WaitStage, project string) registration {
		return registration{stage: stage, project: project}
	}
	cases := []struct {
		name string
		set  []registration
	}{
		{"none", nil},
		{"one attempting", []registration{attempting("alpha")}},
		{"three phases", []registration{waiting(contract.WaitAdmission, "beta"), attempting("alpha"), waiting(contract.WaitRound, "alpha")}},
		{"four with an empty project", []registration{waiting(contract.WaitAdmission, "beta"), waiting(contract.WaitContinuation, ""), attempting("alpha"), waiting(contract.WaitRound, "alpha")}},
		{"queued without projects", []registration{waiting(contract.WaitAdmission, ""), waiting(contract.WaitRPM, ""), attempting("")}},
		{"one project repeated across phases", []registration{attempting("alpha"), attempting("alpha"), waiting(contract.WaitQuotaRestore, "alpha"), waiting(contract.WaitRPM, "alpha")}},
		{"only waiting", []registration{waiting(contract.WaitContinuation, "beta"), waiting(contract.WaitRound, "alpha")}},
	}
	for _, c := range cases {
		for _, ticking := range []bool{false, true} {
			name := c.name
			if ticking {
				name += " on a ticking clock"
			}
			t.Run(name, func(t *testing.T) { crossCheck(t, c.set, ticking) })
		}
	}
}

func nanoStamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func crossCheck(t *testing.T, set []registration, ticking bool) {
	rig := newCallsRig(t, callsNow)
	ticks := 0
	if ticking {
		rig.h.now = func() time.Time {
			ticks++
			rig.now = rig.now.Add(time.Nanosecond)
			return rig.now
		}
	}
	world := standardGateway()
	world.calls.start = callsProcessStart
	world.calls.calls = world.calls.calls[:0:0]
	var queued, inFlight int
	projects := map[string]bool{}
	for i, reg := range set {
		detail := runningCall(func(a *ledgerapi.AdminCall) {
			a.ID, a.Stage, a.Project = strconv.Itoa(i+1), reg.stage, reg.project
			a.Phase = ledgerapi.PhaseOf(reg.stage)
		})
		rig.be.details = append(rig.be.details, detail)
		world.calls.calls = append(world.calls.calls, detail.Call)
		if detail.Call.Phase == ledgerapi.PhaseQueued {
			queued++
		} else {
			inFlight++
		}
		if reg.project != "" {
			projects[reg.project] = true
		}
	}
	world.config().apply(rig.h)
	statusCode, status := rig.get("/admin/v1/status")
	statusTicks := ticks
	listCode, list := rig.get("/admin/v1/calls?segment=running")
	listTicks := ticks - statusTicks
	if statusCode != 200 || listCode != 200 {
		t.Fatalf("status %d, calls %d", statusCode, listCode)
	}
	if ticking && (statusTicks != 2 || listTicks != 2) {
		t.Fatalf("clock reads per request: status %d, calls %d, want the authentication read and one snapshot read each", statusTicks, listTicks)
	}
	if len(world.calls.nows) != 1 || len(rig.readsAt) != 1 {
		t.Fatalf("reads: status %v, calls %v", world.calls.nows, rig.readsAt)
	}
	if status["snapshot_at"] != nanoStamp(world.calls.nows[0]) || list["snapshot_at"] != nanoStamp(rig.readsAt[0]) {
		t.Fatalf("snapshot_at: status %v read at %v, calls %v read at %v", status["snapshot_at"], world.calls.nows[0], list["snapshot_at"], rig.readsAt[0])
	}
	if !ticking && (status["snapshot_at"] != list["snapshot_at"] || !world.calls.nows[0].Equal(callsNow) || !rig.readsAt[0].Equal(callsNow)) {
		t.Fatalf("instants differ on a fixed clock: status %v calls %v", status["snapshot_at"], list["snapshot_at"])
	}
	rows := listAt(t, list["rows"])
	phases := map[string]int{}
	listed := map[string]bool{}
	for _, row := range rows {
		fields := objectAt(t, row)
		phases[fmt.Sprint(fields["phase"])]++
		if project, ok := fields["project"].(string); ok {
			listed[project] = true
		}
	}
	want := map[string]int{}
	for _, reg := range set {
		want[string(ledgerapi.PhaseOf(reg.stage))]++
	}
	if !maps.Equal(phases, want) {
		t.Fatalf("list phases %v want %v", phases, want)
	}
	if list["total"] != float64(len(set)) || len(rows) != len(set) {
		t.Fatalf("list total %v with %d rows for %d registrations", list["total"], len(rows), len(set))
	}
	if status["queued"] != float64(queued) || float64(phases["queued"]) != status["queued"] {
		t.Fatalf("queued: status %#v list %d expected %d", status["queued"], phases["queued"], queued)
	}
	if status["in_flight"] != float64(inFlight) || float64(phases["waiting"]+phases["attempting"]) != status["in_flight"] {
		t.Fatalf("in flight: status %#v list %d expected %d", status["in_flight"], phases["waiting"]+phases["attempting"], inFlight)
	}
	var running []string
	for _, project := range listAt(t, status["running_projects"]) {
		running = append(running, fmt.Sprint(project))
	}
	if !slices.Equal(running, slices.Sorted(maps.Keys(projects))) || !slices.Equal(running, slices.Sorted(maps.Keys(listed))) {
		t.Fatalf("running_projects %v, expected %v, listed %v", running, slices.Sorted(maps.Keys(projects)), slices.Sorted(maps.Keys(listed)))
	}
	if len(set) == 0 {
		return
	}
	code, first := rig.get("/admin/v1/calls?segment=running&limit=1")
	if code != 200 || first["total"] != float64(len(set)) || len(listAt(t, first["rows"])) != 1 {
		t.Fatalf("a one-row page: %d total %#v rows %v", code, first["total"], first["rows"])
	}
	for phase, want := range map[string]float64{"queued": float64(queued), "in_flight": float64(inFlight)} {
		code, filtered := rig.get("/admin/v1/calls?segment=running&limit=1&phase=" + phase)
		if code != 200 || filtered["total"] != want || status[phase] != want {
			t.Fatalf("phase=%s: %d total %#v, status %#v, want %v", phase, code, filtered["total"], status[phase], want)
		}
	}
}
