package engine

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func withCaller(project string) func(*fx) {
	return func(f *fx) {
		caller := contract.Caller{KeyID: "key-1", DirectKey: f.auth.caller != nil && f.auth.caller.DirectKey, Tags: map[string]string{}}
		if project != "" {
			caller.Tags[contract.TagProject] = project
		}
		f.auth.caller = &caller
	}
}

func listAndCall(t *testing.T, model string, mods ...func(*fx)) (listed []string, code int, answer string) {
	t.Helper()
	lf := newModelListFx(t, mods...)
	defer lf.stop()
	listed = listedIDs(t, lf.modelList(http.MethodGet, "/v1/models", modelListHeader()))
	f := newFx(t, mods...)
	defer f.stop()
	w := f.serveReq(f.req(body(model, false)))
	return listed, w.Code, w.Body.String()
}

func TestModelListFollowsTheProjectDefaultPolicy(t *testing.T) {
	fallbacks := []func(*fx){withPolicy("fb-on", fallbackOnline()), withPolicy("fb-off", executionOnline()), withPolicy("pp", contract.PolicyTable{})}
	for _, tc := range []struct {
		name       string
		project    string
		model      string
		models     map[string]ModelPolicy
		accounts   []account.Account
		listed     bool
		code       int
		singleCode int
	}{
		{
			name: "fallback turned on by the project lists a model nobody serves", project: "on", model: "M", listed: true, code: http.StatusOK,
			models:   map[string]ModelPolicy{"M": {Policy: "fb-off", Fallback: []string{"F"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"F"}}},
		},
		{
			name: "without a project the fallback stays off", project: "", model: "M", listed: false, code: http.StatusServiceUnavailable,
			models:   map[string]ModelPolicy{"M": {Policy: "fb-off", Fallback: []string{"F"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"F"}}},
		},
		{
			name: "fallback turned off by the project hides a model nobody serves", project: "off", model: "N", listed: false, code: http.StatusServiceUnavailable,
			models:   map[string]ModelPolicy{"N": {Policy: "fb-on", Fallback: []string{"F"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"F"}}},
		},
		{
			name: "without a project the model default turns the fallback on", project: "", model: "N", listed: true, code: http.StatusOK,
			models:   map[string]ModelPolicy{"N": {Policy: "fb-on", Fallback: []string{"F"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"F"}}},
		},
		{
			name: "a served model that refuses the project default is not listed", project: "on", model: "K", listed: false, code: http.StatusBadRequest, singleCode: http.StatusNotFound,
			models:   map[string]ModelPolicy{"K": {Policies: []string{"standard"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"K"}}},
		},
		{
			name: "the same model is listed without a project", project: "", model: "K", listed: true, code: http.StatusOK, singleCode: http.StatusOK,
			models:   map[string]ModelPolicy{"K": {Policies: []string{"standard"}}},
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"K"}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := append(slices.Clone(fallbacks), withCaller(tc.project), func(f *fx) {
					f.opts.Models = tc.models
					f.opts.Projects = map[string]Project{"on": {Policy: "fb-on"}, "off": {Policy: "fb-off"}}
					f.accounts = tc.accounts
				})
				listed, code, answer := listAndCall(t, tc.model, mods...)
				if slices.Contains(listed, tc.model) != tc.listed || code != tc.code {
					t.Fatalf("listed %v, call %d %s", listed, code, answer)
				}
				if tc.singleCode != 0 {
					f := newModelListFx(t, mods...)
					defer f.stop()
					if code := f.modelList(http.MethodGet, "/v1/models/"+tc.model, modelListHeader()).Code; code != tc.singleCode {
						t.Fatalf("GET /v1/models/%s answered %d, want %d", tc.model, code, tc.singleCode)
					}
				}
			})
		})
	}
}

func TestModelListWithAnUpstreamKeyFollowsTheProjectDefaultPolicy(t *testing.T) {
	for _, tc := range []struct {
		project string
		want    []string
	}{{"eval", []string{"tz"}}, {"", []string{"tk", "tz"}}} {
		synctest.Test(t, func(t *testing.T) {
			f := newModelListFx(t, withPolicy("pp", contract.PolicyTable{}), func(f *fx) {
				f.opts.AllowDirectKeys = true
				f.opts.Models = map[string]ModelPolicy{"tk": {Policies: []string{"standard"}}}
				f.opts.Projects = map[string]Project{"eval": {Policy: "pp"}}
				f.accounts = []account.Account{{ID: "t1", Adapter: "up", Models: []string{"tk", "tz"}, Template: true}, {ID: "a1", Adapter: "up", Models: []string{"m"}}}
				f.auth.caller = &contract.Caller{KeyID: "k", DirectKey: true}
			}, withCaller(tc.project))
			defer f.stop()
			header := modelListHeader(func(h http.Header) { h.Set(headerUpstreamKey, "up-test-key") })
			if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", header)); !slices.Equal(got, tc.want) {
				t.Fatalf("project %q: listed %v, want %v", tc.project, got, tc.want)
			}
		})
	}
}

func TestModelListIsUnchangedWhenTheProjectSetsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		models := map[string]ModelPolicy{"m": {Policies: []string{"standard"}}, "m2": {}}
		var lists [][]string
		for _, mods := range [][]func(*fx){
			{func(f *fx) { f.opts.Models = models }},
			{func(f *fx) {
				f.opts.Models = models
				f.opts.Projects = map[string]Project{"eval": {Deadline: policyPtr(time.Second)}}
			}, withCaller("eval")},
			{func(f *fx) {
				f.opts.Models = models
				f.opts.Projects = map[string]Project{"eval": {Deadline: policyPtr(time.Second)}}
			}, withCaller("other")},
			{func(f *fx) { f.opts.Models = models }, withCaller("other")},
		} {
			f := newModelListFx(t, mods...)
			lists = append(lists, listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())))
			f.stop()
		}
		if len(lists[0]) == 0 {
			t.Fatal("nothing was listed")
		}
		for _, got := range lists[1:] {
			if !slices.Equal(got, lists[0]) {
				t.Fatalf("lists %v", lists)
			}
		}
	})
}

func TestModelListRefusalFromAuthenticationIsCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newModelListFx(t, func(f *fx) {
			f.authResult = &contract.AuthVerdict{KeyID: "key-1", Reject: &contract.Reject{Status: 400, Code: "project_required", Message: "this key must name a project in X-Godwit-Project"}}
		})
		defer f.stop()
		w := f.modelList(http.MethodGet, "/v1/models", modelListHeader())
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "project_required") || f.count(SlotEngine, "", EventModelListRefused) != 1 {
			t.Fatalf("%d %s, counted %d", w.Code, w.Body.String(), f.count(SlotEngine, "", EventModelListRefused))
		}
	})
}

func TestModelListNeverCarriesTheProjectHeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newModelListFx(t, withCaller("eval"), func(f *fx) { f.opts.Projects = map[string]Project{"eval": {Deadline: policyPtr(time.Second)}} })
		defer f.stop()
		w := f.modelList(http.MethodGet, "/v1/models", modelListHeader(func(h http.Header) { h.Set(contract.HeaderProject, "eval") }))
		if w.Code != http.StatusOK || len(w.Header().Values("X-Godwit-Project")) != 0 {
			t.Fatalf("%d %v", w.Code, w.Header())
		}
	})
}
