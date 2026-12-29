package engine

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func committed() error { return nil }

func wantConflict(t *testing.T, err error, reason string, names ...string) {
	t.Helper()
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Reason != reason || !slices.Equal(conflict.Names, names) {
		t.Fatalf("error %v, want the conflict %q of %q", err, reason, names)
	}
}

func TestWithStoredProjects(t *testing.T) {
	file := Options{Projects: map[string]Project{"eval": {Policy: "p"}}, ProjectNames: []string{"eval", "empty"}}
	merged, err := file.WithStoredProjects(map[string]Project{"team": {Policy: "q"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Projects) != 2 || merged.Projects["eval"].Stored || !merged.Projects["team"].Stored || len(file.Projects) != 1 {
		t.Fatalf("merged %+v from %+v", merged.Projects, file.Projects)
	}
	if !merged.configures("eval") || !merged.configures("empty") || merged.configures("team") {
		t.Fatal("the names of the file and of the store are mixed up")
	}
	again, err := merged.WithStoredProjects(map[string]Project{"other": {}})
	if err != nil {
		t.Fatal(err)
	}
	if _, stays := again.Projects["team"]; stays || len(again.Projects) != 2 {
		t.Fatalf("the stored projects were not replaced: %+v", again.Projects)
	}
	for _, name := range []string{"eval", "empty"} {
		_, err := file.WithStoredProjects(map[string]Project{name: {}, "team": {}})
		wantConflict(t, err, ReasonProjectConflict, name)
		if !strings.Contains(err.Error(), `"`+name+`"`) {
			t.Fatalf("the error does not name the project: %v", err)
		}
	}
	if none, err := (Options{}).WithStoredProjects(nil); err != nil || none.Projects != nil {
		t.Fatalf("nothing stored: %+v %v", none.Projects, err)
	}
}

func TestStoredProjectChangesApplyAtOnceAndSurviveAReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, heldUpstream(release), withProject("team", nil))
		t.Cleanup(f.stop)
		defer close(release)
		one := Project{Limits: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, Written: LimitFields{MaxConcurrency: true, QueueLimit: true}}
		if err := f.eng.ChangeStoredProject("team", &one, committed); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, f.opts)); err != nil {
			t.Fatal(err)
		}
		first := serveAsync(f, gateReq(f, false))
		second := serveAsync(f, gateReq(f, false))
		if rec := finished(t, serveAsync(f, gateReq(f, false)), "a call past the full queue"); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status %d, want 429", rec.Code)
		}
		if err := f.eng.ChangeStoredProject("team", nil, committed); err != nil {
			t.Fatal(err)
		}
		letOne(t, release)
		letOne(t, release)
		if a, b := finished(t, first, "the first call"), finished(t, second, "the queued call"); a.Code != http.StatusOK || b.Code != http.StatusOK {
			t.Fatalf("status %d and %d", a.Code, b.Code)
		}
	})
}

func TestARefusedStoredProjectChangesNothing(t *testing.T) {
	f := newFx(t, withProject("eval", &Project{Models: []string{"m"}}), func(f *fx) { f.opts.ProjectNames = []string{"eval", "empty"} })
	if err := f.eng.ChangeStoredProject("team", &Project{Models: []string{"m"}}, committed); err != nil {
		t.Fatal(err)
	}
	before := f.eng.opts.Load()
	never := func() error { t.Fatal("the change was saved"); return nil }
	for _, name := range []string{"eval", "empty"} {
		wantConflict(t, f.eng.ChangeStoredProject(name, &Project{}, never), ReasonProjectConflict, name)
	}
	if err := f.eng.ChangeStoredProject("team", &Project{Policy: "nope"}, never); err == nil || !strings.Contains(err.Error(), `stored project "team"`) {
		t.Fatalf("an undefined policy: %v", err)
	}
	full := errors.New("disk full")
	if err := f.eng.ChangeStoredProject("team", nil, func() error { return full }); !errors.Is(err, full) {
		t.Fatalf("a failed save: %v", err)
	}
	if f.eng.opts.Load() != before {
		t.Fatal("a refused change published options")
	}
}

func TestReloadRefusesAFileThatTakesAStoredName(t *testing.T) {
	f := newFx(t)
	if err := f.eng.ChangeStoredProject("team", &Project{Models: []string{"m"}}, committed); err != nil {
		t.Fatal(err)
	}
	before := f.eng.opts.Load()
	next := f.opts
	next.ProjectNames = []string{"team"}
	wantConflict(t, f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)), ReasonProjectConflict, "team")
	if f.eng.opts.Load() != before {
		t.Fatal("the refused file is in force")
	}
}

func TestPluginCheckGuardsEveryReload(t *testing.T) {
	f := newFx(t)
	taken := &ConflictError{Reason: "taken", Names: []string{"k"}}
	wantConflict(t, f.eng.SetPluginCheck(func(*pluginrt.Set) error { return taken }), "taken", "k")
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, f.opts)); err != nil {
		t.Fatalf("a check that was refused stays: %v", err)
	}
	var refuse bool
	if err := f.eng.SetPluginCheck(func(set *pluginrt.Set) error {
		if set == nil {
			t.Error("no plugin set")
		}
		if refuse {
			return taken
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refuse = true
	gen, before := f.setGen(), f.eng.opts.Load()
	wantConflict(t, f.eng.Reload(t.Context(), ReplaceConfig(f.entries, f.opts)), "taken", "k")
	if f.setGen() != gen || f.eng.opts.Load() != before {
		t.Fatal("the refused set is in force")
	}
}
