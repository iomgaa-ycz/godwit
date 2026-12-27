package config

import (
	"io"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestCfgModels(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      map[string]engine.ModelPolicy
	}{
		{"not written", "", nil},
		{"a fallback", "models:\n  m1:\n    fallback: [m2]\n", map[string]engine.ModelPolicy{"m1": {Fallback: []string{"m2"}}}},
		{"nothing under a model", "models:\n  m1:\n", map[string]engine.ModelPolicy{"m1": {}}},
		{"an empty mapping", "models:\n  m1: {}\n", map[string]engine.ModelPolicy{"m1": {}}},
		{"strategy only", "models:\n  m1:\n    strategy: smart\n", map[string]engine.ModelPolicy{"m1": {Strategy: "smart"}}},
		{"auto", "models:\n  m1:\n    affinity: auto\n", map[string]engine.ModelPolicy{"m1": {Affinity: engine.AffinityAuto}}},
		{"session", "models:\n  m1:\n    affinity: session\n", map[string]engine.ModelPolicy{"m1": {Affinity: engine.AffinitySession}}},
		{"turn", "models:\n  m1:\n    affinity: turn\n", map[string]engine.ModelPolicy{"m1": {Affinity: engine.AffinityTurn}}},
		{"off", "models:\n  m1:\n    affinity: off\n", map[string]engine.ModelPolicy{"m1": {Affinity: engine.AffinityOff}}},
		{
			"two models", "models:\n  m1:\n    strategy: weighted\n    affinity: session\n  m2:\n    strategy: ordered\n",
			map[string]engine.ModelPolicy{"m1": {Strategy: "weighted", Affinity: engine.AffinitySession}, "m2": {Strategy: "ordered"}},
		},

		{"a strategy no plugin may register", "models:\n  m1:\n    strategy: no-such\n", map[string]engine.ModelPolicy{"m1": {Strategy: "no-such"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfgOK(t, cfgHead+tc.src).Options.Models; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Models = %+v, want %+v", got, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name, src string
		wants     []string

		secret string
	}{
		{"empty affinity", "models:\n  m1:\n    affinity: \"\"\n", []string{`"m1"`, "affinity", "empty"}, ""},
		{"empty strategy", "models:\n  m1:\n    strategy: \"\"\n", []string{`"m1"`, "strategy", "empty"}, ""},
		{"affinity misspelt", "models:\n  m1:\n    affinity: sesion\n", []string{`"m1"`, "affinity must be one of auto, session, turn, off"}, "sesion"},
		{"an affinity magpie has and Godwit lacks", "models:\n  m1:\n    affinity: strict\n", []string{`"m1"`, "affinity must be one of"}, "strict"},
		{"an unknown field", "models:\n  m1:\n    strategy: smart\n    weight: 3\n", []string{"line 6", "weight"}, ""},
		{"a model written twice", "models:\n  m1: {}\n  m1: {}\n", []string{"line 5", "already defined at line 4"}, ""},
		{"an empty model name", "models:\n  \"\": {}\n", []string{"a model name is empty"}, ""},
		{"a model that is no mapping", "models:\n  m1: smart\n", []string{"line 4"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+tc.src)
			cfgHas(t, msg, append([]string{path}, tc.wants...)...)
			if tc.secret != "" && strings.Contains(msg, tc.secret) {
				t.Errorf("error %q quotes the value %q", msg, tc.secret)
			}
		})
	}
}

func acctOne(t *testing.T, body string) (models []string, upstream map[string]string, weight, priority int) {
	t.Helper()
	dir := acctDir(t)
	p := acctPut(t, dir, "x.json", body)
	accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	a := accts[0]
	if r, _, err := ReadAccount(p); err != nil || !slices.Equal(r.Models, a.Models) || !maps.Equal(r.UpstreamNames, a.UpstreamNames) ||
		r.Weight != a.Weight || r.Priority != a.Priority {
		t.Errorf("ReadAccount gives %+v, %v; LoadAccounts %+v", r, err, a)
	}
	return a.Models, a.UpstreamNames, a.Weight, a.Priority
}

func TestAcctWeightPriorityAndAliasesAreRead(t *testing.T) {
	const head = `{"adapter":"some-adapter","credential":"` + acctKey + `",`
	for _, tc := range []struct {
		name, fields     string
		weight, priority int
	}{
		{"neither written", ``, 0, 0},
		{"weight 0, counted as 1 by the account table", `"weight":0,`, 0, 0},
		{"weight 1", `"weight":1,`, 1, 0},
		{"weight at its ceiling", `"weight":1000,`, 1000, 0},
		{"a positive priority", `"priority":5,`, 0, 5},
		{"a negative priority", `"priority":-3,`, 0, -3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, w, p := acctOne(t, head+tc.fields+`"models":["m"]}`)
			if w != tc.weight || p != tc.priority {
				t.Errorf("weight %d, priority %d; want %d, %d", w, p, tc.weight, tc.priority)
			}
		})
	}
	for _, tc := range []struct {
		name, models string
		want         []string
		upstream     map[string]string
	}{
		{"strings", `["m1","m2"]`, []string{"m1", "m2"}, nil},
		{"an alias", `["m1",{"name":"vendor/m-2","alias":"m2"}]`, []string{"m1", "m2"}, map[string]string{"m2": "vendor/m-2"}},

		{"an object of one name", `[{"name":"m1","alias":"m1"}]`, []string{"m1"}, nil},

		{"two that swap names", `[{"name":"x","alias":"y"},{"name":"y","alias":"x"}]`, []string{"y", "x"}, map[string]string{"y": "x", "x": "y"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models, upstream, _, _ := acctOne(t, head+`"models":`+tc.models+`}`)
			if !slices.Equal(models, tc.want) || !maps.Equal(upstream, tc.upstream) {
				t.Errorf("models %q, upstream names %v; want %q, %v", models, upstream, tc.want, tc.upstream)
			}
		})
	}
	models, upstream, _, _ := acctOne(t, `{"adapter":"some-adapter","template":true,"models":[{"name":"vendor/m","alias":"m"}]}`)
	if !slices.Equal(models, []string{"m"}) || upstream["m"] != "vendor/m" {
		t.Errorf("a template account with an alias: %q, %v", models, upstream)
	}
}

func TestAcctWeightPriorityAndAliasesAreChecked(t *testing.T) {
	const head = `{"adapter":"some-adapter","credential":"` + acctKey + `",`
	for _, tc := range []struct {
		name, fields string
		wants        []string
	}{
		{"weight below 0", `"weight":-1,"models":["m"]`, []string{"weight is -1", "0 (counted as 1) to 1000"}},
		{"weight above 1000", `"weight":1001,"models":["m"]`, []string{"weight is 1001"}},
		{"weight not a whole number", `"weight":1.5,"models":["m"]`, []string{"weight"}},
		{"priority a string", `"priority":"1","models":["m"]`, []string{"priority"}},
		{"alias written twice", `"models":["m1",{"name":"vendor/m","alias":"m1"}]`, []string{"models[1]", `alias "m1"`, "models[0]"}},
		{"name written twice", `"models":[{"name":"vendor/m","alias":"m1"},{"name":"vendor/m","alias":"m2"}]`, []string{"models[1]", `name "vendor/m"`, "models[0]"}},
		{"a string that is another's name", `"models":[{"name":"m2","alias":"m1"},"m2"]`, []string{"models[1]", `name "m2"`}},
		{"the same string twice", `"models":["m","m"]`, []string{"models[1]", `alias "m"`}},
		{"no name", `"models":[{"alias":"m1"}]`, []string{"models[0]", `"name"`, "missing or empty"}},
		{"an empty alias", `"models":[{"name":"vendor/m","alias":""}]`, []string{"models[0]", `"alias"`, "missing or empty"}},
		{"uppercase name", `"models":[{"name":"x1","alias":"y","NAME":"z"}]`, []string{"models[0]", `unknown field "NAME"`}},
		{"mixed case alias", `"models":[{"name":"x1","alias":"y","Alias":"z"}]`, []string{"models[0]", `unknown field "Alias"`}},
		{"an unknown field in an item", `"models":[{"name":"vendor/m","alias":"m","weight":2}]`, []string{"models[0]", `unknown field "weight"`}},
		{"an empty string", `"models":[""]`, []string{"models[0]", "empty"}},
		{"a number", `"models":[7]`, []string{"models[0]", "a model name or an object"}},
		{"null", `"models":[null]`, []string{"models[0]", "a model name or an object"}},
		{"models not a list", `"models":"m"`, []string{"models must be a list"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "x.json", head+tc.fields+`}`)
			err := acctLoadErr(t, dir)
			acctWantIn(t, err, append([]string{p}, tc.wants...)...)
			if strings.Contains(err.Error(), acctKey) {
				t.Errorf("error holds the key: %q", err)
			}
			if strings.Contains(err.Error(), "jsontext") {
				t.Errorf("error names a Go type: %q", err)
			}
			if _, _, rerr := ReadAccount(p); rerr == nil || rerr.Error() != err.Error() {
				t.Errorf("ReadAccount error %v, LoadAccounts error %v, want the same", rerr, err)
			}
		})
	}

	for _, f := range []string{`"weight":0`, `"weight":2`, `"priority":0`, `"priority":-1`} {
		t.Run("template "+f, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "t.json", `{"adapter":"some-adapter","models":["m"],"template":true,`+f+`}`)
			acctWantIn(t, acctLoadErr(t, dir), p, strings.Split(f, `"`)[1], "template")
		})
	}
}
