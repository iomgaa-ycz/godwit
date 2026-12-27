package engine

import (
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func TestAdminViewReportsModelsPoliciesAndFlags(t *testing.T) {
	f := newFx(t, withStrategies("pick"), func(f *fx) {
		f.opts.Proxy = "http://proxy.test:3128"
		f.opts.AllowDirectKeys = true
		f.opts.Models = map[string]ModelPolicy{
			"zeta":  {Strategy: "pick", Fallback: []string{"m"}, Policy: "mine", Policies: []string{"mine", "standard"}},
			"alpha": {},
		}
		f.opts.Policies = map[string]PolicyDefinition{"mine": {Base: "standard"}}
	})
	view := f.eng.AdminView()
	defer view.Release()

	models := view.Models()
	if len(models) != 2 || models[0].Model != "alpha" || models[1].Model != "zeta" {
		t.Fatalf("models %+v, want alpha then zeta", models)
	}
	if got := models[0]; got.Policy != contract.StandardPolicy || got.Strategy != "" || got.Fallback == nil || len(got.Fallback) != 0 || got.Policies != nil {
		t.Fatalf("an unset model reads %+v, want the standard policy and empty non-nil fallback", got)
	}
	if got := models[1]; got.Strategy != "pick" || got.Policy != "mine" || !slices.Equal(got.Fallback, []string{"m"}) || !slices.Equal(got.Policies, []string{"mine", "standard"}) {
		t.Fatalf("a configured model reads %+v", got)
	}

	policies := view.Policies()
	names := make([]string, 0, len(policies))
	for _, p := range policies {
		names = append(names, p.Name)
		if p.Name == "mine" && (p.Base != "standard" || p.Plugin != "") {
			t.Fatalf("custom policy %+v, want base standard and no plugin", p)
		}
		if p.Name == contract.StandardPolicy && (p.Base != "" || p.Plugin != "") {
			t.Fatalf("standard policy %+v, want no base and no plugin", p)
		}
	}
	if !slices.IsSorted(names) || !slices.Contains(names, "mine") || !slices.Contains(names, contract.StandardPolicy) {
		t.Fatalf("policy names %v, want a sorted list with mine and standard", names)
	}

	if got := view.Flags(); !got.ProxySet || !got.AllowDirectKeys || got.ForwardAllHeaders || got.ExposeAccountHeader {
		t.Fatalf("flags %+v", got)
	}
	if view.DetailLimit() < 2 {
		t.Fatalf("detail limit %d", view.DetailLimit())
	}
	if got := view.AuthPlugins(); !slices.Equal(got, []string{"auth"}) {
		t.Fatalf("auth plugins %v", got)
	}
	if !slices.Contains(view.Members(), "auth") {
		t.Fatalf("members %v lack the auth plugin", view.Members())
	}
	if _, _, ok := view.Service("absent"); ok {
		t.Fatal("an absent service was found")
	}
}

func TestAdminViewOptionsAreACopy(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{"alpha": {Fallback: []string{"m"}}}
	})
	view := f.eng.AdminView()
	defer view.Release()
	view.opts.Models["alpha"].Fallback[0] = "changed"
	delete(view.opts.Models, "alpha")
	other := f.eng.AdminView()
	defer other.Release()
	if got := other.Models(); len(got) != 1 || got[0].Fallback[0] != "m" {
		t.Fatalf("a view changed the options in force: %+v", got)
	}
}

func TestAdminViewKeepsOneSnapshotAcrossAReload(t *testing.T) {
	f := newFx(t, func(f *fx) { f.opts.Models = map[string]ModelPolicy{"alpha": {}} })
	view := f.eng.AdminView()
	defer view.Release()
	next := f.opts
	next.Models = map[string]ModelPolicy{"beta": {}}
	next.DetailLimit = 8
	reloaded := make(chan error, 1)
	go func() { reloaded <- f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)) }()
	select {
	case err := <-reloaded:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a reload waited for a view that was still held")
	}
	if got := view.Models(); len(got) != 1 || got[0].Model != "alpha" || view.DetailLimit() == 8 {
		t.Fatalf("the held view reads %+v with detail limit %d, want the options it was taken with", got, view.DetailLimit())
	}
	fresh := f.eng.AdminView()
	defer fresh.Release()
	if got := fresh.Models(); len(got) != 1 || got[0].Model != "beta" || fresh.DetailLimit() != 8 {
		t.Fatalf("a new view reads %+v with detail limit %d, want the reloaded options", got, fresh.DetailLimit())
	}
}

func TestAdminViewDoesNotHoldThePublishLock(t *testing.T) {
	f := newFx(t)
	view := f.eng.AdminView()
	defer view.Release()
	if !f.eng.publishMu.TryLock() {
		t.Fatal("a held view keeps the publish lock")
	}
	f.eng.publishMu.Unlock()
}

func TestAdminViewPairsTheSetWithTheOptionsUnderConcurrentReloads(t *testing.T) {
	f := newFx(t, withStrategies("pick"), func(f *fx) {
		f.opts.DetailLimit = 4
		f.opts.Models = map[string]ModelPolicy{"alpha": {Strategy: "pick"}}
	})
	withStrategy := f.opts
	without := f.opts
	without.DetailLimit = 8
	without.Models = map[string]ModelPolicy{"beta": {}}
	var plain []pluginrt.Entry
	for _, e := range f.entries {
		if e.ID != "strategy-pick" {
			plain = append(plain, e)
		}
	}

	stop := make(chan struct{})
	reloaded := make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				reloaded <- nil
				return
			default:
			}
			change := ReplaceConfig(f.entries, withStrategy)
			if i%2 == 1 {
				change = ReplaceConfig(plain, without)
			}
			if err := f.eng.Reload(t.Context(), change); err != nil {
				reloaded <- err
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				view := f.eng.AdminView()
				models, members, limit := view.Models(), view.Members(), view.DetailLimit()
				view.Release()
				has := slices.Contains(members, "strategy-pick")
				if has != (models[0].Model == "alpha") || has != (limit == 4) {
					t.Errorf("a view mixed two configurations: models %+v members %v limit %d", models, members, limit)
					return
				}
			}
		})
	}
	wg.Wait()
	close(stop)
	if err := <-reloaded; err != nil {
		t.Fatal(err)
	}
}

func TestModelsWithoutCallableFollowsTheCandidatePredicate(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{"Alpha": {}}
		f.accounts = []account.Account{
			{ID: "a", Adapter: "up", Models: []string{"Beta"}},
			{ID: "b", Adapter: "up", Models: []string{"Gamma"}},
			{ID: "tpl", Adapter: "up", Models: []string{"Hidden"}, Template: true},
		}
	})
	now := time.Now()
	view := f.eng.AdminView()
	if got := view.ModelsWithoutCallable(now); !slices.Equal(got, []string{"Alpha"}) {
		t.Fatalf("models without a callable account %v, want only the configured one that no account serves", got)
	}
	view.Release()

	f.openBreaker("b")
	view = f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(now); !slices.Equal(got, []string{"Alpha", "Gamma"}) {
		t.Fatalf("models without a callable account %v, want Alpha and Gamma after the breaker of b opened", got)
	}
	if got := view.ModelsWithoutCallable(now.Add(24 * time.Hour)); slices.Contains(got, "Gamma") {
		t.Fatalf("models %v still lists Gamma after the open interval", got)
	}
}

func TestModelsWithoutCallableUsesTheModelListSpelling(t *testing.T) {
	f := newListingModelListFx(t, func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{"ALPHA": {}}
		f.accounts = []account.Account{
			{ID: "b", Adapter: "up", Models: []string{"Beta"}},
			{ID: "c", Adapter: "up", Models: []string{"BETA"}},
			{ID: "a", Adapter: "up", Models: []string{"alpha"}},
		}
	})
	listed := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader()))
	for _, id := range []string{"a", "b", "c"} {
		f.openBreaker(id)
	}
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(time.Now()); !slices.Equal(got, listed) {
		t.Fatalf("spellings %v, the model list uses %v", got, listed)
	}
}

func TestModelsWithoutCallableSeesLocksAndCooldowns(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.accounts = []account.Account{
			{ID: "cooling", Adapter: "up", Models: []string{"m1"}},
			{ID: "locked", Adapter: "up", Models: []string{"m2"}},
			{ID: "free", Adapter: "up", Models: []string{"m3"}},
		}
	})
	now := time.Now()
	if err := f.acct.Fail("cooling", 1, "m1", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(time.Hour)},
	}, false, now); err != nil {
		t.Fatal(err)
	}
	if err := f.acct.Fail("locked", 1, "m2", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
	}, false, now); err != nil {
		t.Fatal(err)
	}
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(now); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("models without a callable account %v, want the cooling and the locked one", got)
	}
	if got := view.ModelsWithoutCallable(now.Add(2 * time.Hour)); !slices.Equal(got, []string{"m2"}) {
		t.Fatalf("models without a callable account %v after the cooldown, want only the locked one", got)
	}
}

func TestModelsWithoutCallableSeesAnOccupiedHalfOpenProbe(t *testing.T) {
	f := newFx(t)
	f.openBreaker("a1")
	later := time.Now().Add(24 * time.Hour)
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(later.Add(-24 * time.Hour)); !slices.Equal(got, []string{"m", "m2"}) {
		t.Fatalf("models %v, want both while the breaker is open", got)
	}
	if got := view.ModelsWithoutCallable(later); len(got) != 0 {
		t.Fatalf("models %v, want none once a probe may be sent", got)
	}
	if tk, _ := f.eng.breakers.Enter("a1", 1, later, "probe/1"); tk == nil {
		t.Fatal("no probe granted")
	}
	if got := view.ModelsWithoutCallable(later); !slices.Equal(got, []string{"m", "m2"}) {
		t.Fatalf("models %v, want both while the half-open probe is occupied", got)
	}
}

func TestModelsWithoutCallablePrefersHandWrittenAndReachableSpellings(t *testing.T) {
	f := newListingModelListFx(t, func(f *fx) {
		f.ups = append(f.ups, &fakeUpstream{f: f, name: "far", proto: protoUp})
		f.accounts = []account.Account{
			{ID: "a-auto", Adapter: "up", AutoModels: true, AutoModelsSet: true},
			{ID: "b-hand", Adapter: "up", Models: []string{"Gamma"}},
			{ID: "c-far", Adapter: "far", Models: []string{"DELTA"}},
			{ID: "d-near", Adapter: "up", Models: []string{"Delta"}},
		}
	})
	id := identityOf(t, f, "a-auto")
	if _, err := f.acct.SetGoodList("a-auto", id, []string{"GAMMA"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-auto", "b-hand", "c-far", "d-near"} {
		f.openBreaker(name)
	}
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(time.Now()); !slices.Equal(got, []string{"Delta", "Gamma"}) {
		t.Fatalf("models %v, want the hand-written spelling and the spelling of the reachable account", got)
	}
}

func TestModelsWithoutCallableCountsUnreachableAccounts(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.ups = append(f.ups, &fakeUpstream{f: f, name: "far", proto: protoUp})
		f.accounts = []account.Account{
			{ID: "near", Adapter: "up", Models: []string{"m1"}},
			{ID: "far", Adapter: "far", Models: []string{"m2"}},
		}
	})
	if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("the model list reads %v, want only the reachable model", got)
	}
	f.openBreaker("near")
	f.openBreaker("far")
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(time.Now()); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("models %v, want the model of the unreachable account too", got)
	}
}

func TestModelsWithoutCallableMatchesTheModelListForMixedAccounts(t *testing.T) {
	f := newListingModelListFx(t, func(f *fx) {
		f.accounts = []account.Account{
			{ID: "a-auto", Adapter: "up", AutoModels: true, AutoModelsSet: true, Models: []string{"Zeta"}},
			{ID: "b-hand", Adapter: "up", Models: []string{"GAMMA", "zeta"}},
			{ID: "c-hand", Adapter: "up", Models: []string{"Gamma", "Sigma"}},
		}
	})
	id := identityOf(t, f, "a-auto")
	if _, err := f.acct.SetGoodList("a-auto", id, []string{"gamma", "Kappa"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	listed := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader()))
	for _, name := range []string{"a-auto", "b-hand", "c-hand"} {
		f.openBreaker(name)
	}
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(time.Now()); !slices.Equal(got, listed) {
		t.Fatalf("spellings %v, the model list uses %v", got, listed)
	}
}

func TestAdminViewFlagsFollowEachOption(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(*Options)
		want AdminFlags
	}{
		"none":     {func(*Options) {}, AdminFlags{}},
		"direct":   {func(o *Options) { o.Proxy = "direct" }, AdminFlags{ProxySet: true}},
		"url":      {func(o *Options) { o.Proxy = "http://user:pw@proxy.test:3128" }, AdminFlags{ProxySet: true}},
		"byok":     {func(o *Options) { o.AllowDirectKeys = true }, AdminFlags{AllowDirectKeys: true}},
		"forward":  {func(o *Options) { o.ForwardAllHeaders = true }, AdminFlags{ForwardAllHeaders: true}},
		"identity": {func(o *Options) { o.ExposeAccountHeader = true }, AdminFlags{ExposeAccountHeader: true}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFx(t, func(f *fx) { tc.mod(&f.opts) })
			view := f.eng.AdminView()
			defer view.Release()
			if got := view.Flags(); got != tc.want {
				t.Fatalf("flags %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAdminViewNamesThePluginThatProvidesAPolicy(t *testing.T) {
	f := newFx(t, withPolicy("steady", experimentTable()))
	view := f.eng.AdminView()
	defer view.Release()
	for _, p := range view.Policies() {
		if p.Name != "steady" {
			continue
		}
		if p.Plugin != "policy-steady" || p.Base != "" || p.Table.RetryBudget == nil {
			t.Fatalf("policy %+v, want the providing plugin, no base and the plugin's table", p)
		}
		return
	}
	t.Fatalf("no policy named steady in %+v", view.Policies())
}

func TestModelsWithoutCallableSortsByTheDisplayedSpelling(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.accounts = []account.Account{
			{ID: "a", Adapter: "up", Models: []string{"Zed", "alpha", "Mu", "beta", "Xi", "chi"}},
		}
	})
	f.openBreaker("a")
	view := f.eng.AdminView()
	defer view.Release()
	if got := view.ModelsWithoutCallable(time.Now()); !slices.Equal(got, []string{"Mu", "Xi", "Zed", "alpha", "beta", "chi"}) {
		t.Fatalf("models %v, want the byte order of the displayed names", got)
	}
}

func TestAdminViewPolicyTablesAreCopiesOfThePublishedOnes(t *testing.T) {
	f := newFx(t, withPolicy("steady", experimentTable()))
	first := f.eng.AdminView()
	for _, p := range first.Policies() {
		if p.Table.RetryBudget != nil {
			*p.Table.RetryBudget = 1
		}
		if p.Table.Transient != nil {
			p.Table.Transient.MaxFailures = 1
		}
	}
	first.Release()
	second := f.eng.AdminView()
	defer second.Release()
	for _, p := range second.Policies() {
		if p.Name != "steady" {
			continue
		}
		if p.Table.RetryBudget == nil || *p.Table.RetryBudget != contract.Unlimited || p.Table.Transient.MaxFailures != contract.Unlimited {
			t.Fatalf("a caller changed the published table: %+v", p.Table)
		}
	}
}

func TestClonePolicyTableCopiesEveryField(t *testing.T) {
	var table contract.PolicyTable
	value := reflect.ValueOf(&table).Elem()
	for i := range value.NumField() {
		field := value.Field(i)
		if field.Kind() != reflect.Pointer {
			t.Fatalf("field %s is not a pointer; clonePolicyTable must be revisited", value.Type().Field(i).Name)
		}
		field.Set(reflect.New(field.Type().Elem()))
	}
	clone := clonePolicyTable(table)
	if !reflect.DeepEqual(table, clone) {
		t.Fatalf("clone differs: %+v vs %+v", clone, table)
	}
	copied := reflect.ValueOf(clone)
	for i := range copied.NumField() {
		if copied.Field(i).Pointer() == value.Field(i).Pointer() {
			t.Fatalf("field %s shares its pointer", value.Type().Field(i).Name)
		}
	}
}
