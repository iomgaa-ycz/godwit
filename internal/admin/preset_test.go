package admin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestPresetCatalogueFields(t *testing.T) {
	type row struct {
		id, group, metering, auth, topUp, low string
		models                                int
	}
	want := []row{
		{"glm-coding", "plan", "quota", "key", "", "", 1},
		{"glm-coding-intl", "plan", "quota", "key", "", "", 1},
		{"minimax-token", "plan", "quota", "key", "", "", 1},
		{"minimax-token-intl", "plan", "quota", "key", "", "", 1},
		{"openai", "payg", "none", "key", "", "", 0},
		{"deepseek", "payg", "balance", "key", "https://platform.deepseek.com/top_up", "100 CNY", 1},
		{"kimi-code", "plan", "quota", "key", "", "", 1},
		{"kimi-code-intl", "plan", "quota", "key", "", "", 1},
		{"qwen", "payg", "none", "key", "", "", 1},
		{"qwen-cn", "payg", "none", "key", "", "", 1},
		{"qwen-token-plan", "plan", "none", "key", "", "", 1},
		{"bailian-token-plan", "plan", "none", "key", "", "", 1},
		{"anthropic", "payg", "none", "key", "", "", 0},
		{"codex", "login", "quota", "device_code", "", "", 1},
	}
	got := presets()
	if len(got) != len(want) {
		t.Fatalf("%d presets, want %d", len(got), len(want))
	}
	for i, w := range want {
		p := got[i]
		low := ""
		if p.LowBalance != nil {
			low = p.LowBalance.Amount + " " + p.LowBalance.Currency
		}
		topUp := ""
		if p.TopUpURL != nil {
			topUp = *p.TopUpURL
		}
		if p.ID != w.id || p.Group != w.group || p.Metering != w.metering || p.Auth != w.auth || topUp != w.topUp || low != w.low || len(p.SuggestedModels) != w.models {
			t.Fatalf("%d: %+v", i, p)
		}
		if p.SuggestedModels == nil || p.Settings == nil {
			t.Fatalf("%s: a list or object is nil", p.ID)
		}
	}
}

func TestPresetEncodingNeverHasNullLists(t *testing.T) {
	b, err := json.Marshal(presets())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"suggested_models":null`) || strings.Contains(string(b), `"settings":null`) {
		t.Fatal("null list or object")
	}
}

func TestSameAdapterPresetsAreNeverMutuallyInclusive(t *testing.T) {
	list := presets()
	for i := range list {
		for j := range list {
			if i == j || list[i].Adapter != list[j].Adapter {
				continue
			}
			a, okA := normalizedSettings(list[i].Settings)
			b, okB := normalizedSettings(list[j].Settings)
			if !okA || !okB {
				t.Fatal("settings do not normalize")
			}
			if jsonSubset(a, b) {
				t.Fatalf("%s settings are a subset of %s settings", list[i].ID, list[j].ID)
			}
		}
	}
}

func TestEveryPresetMatchesItsOwnSettingsAlone(t *testing.T) {
	list := presets()
	for _, p := range list {
		raw, err := json.Marshal(p.Settings)
		if err != nil {
			t.Fatal(err)
		}
		got := presetFor(list, p.Adapter, raw)
		if got == nil || got.ID != p.ID {
			t.Fatalf("%s matched %v", p.ID, got)
		}
		extra := strings.TrimSuffix(string(raw), "}") + `,"unrelated":1}`
		if len(p.Settings) == 0 {
			extra = `{"unrelated":1}`
		}
		if got := presetFor(list, p.Adapter, json.RawMessage(extra)); got == nil || got.ID != p.ID {
			t.Fatalf("%s lost its match with extra settings", p.ID)
		}
		if got := presetFor(list, p.Adapter+"-other", raw); got != nil {
			t.Fatalf("%s matched another adapter", p.ID)
		}
	}
}

func TestPresetDerivation(t *testing.T) {
	list := []preset{
		{ID: "one", Adapter: "x", Settings: map[string]any{"a": "1", "n": json.Number("1"), "nested": map[string]any{"k": true}, "list": []any{"p", "q"}}},
		{ID: "empty", Adapter: "y", Settings: map[string]any{}},
		{ID: "wide", Adapter: "z", Settings: map[string]any{"big": json.Number("1e5")}},
	}
	for name, tc := range map[string]struct {
		adapter, settings, want string
	}{
		"exact":                  {"x", `{"a":"1","n":1,"nested":{"k":true},"list":["p","q"]}`, "one"},
		"extra keys":             {"x", `{"a":"1","n":1,"nested":{"k":true},"list":["p","q"],"more":0}`, "one"},
		"number spelling":        {"x", `{"a":"1","n":1.0,"nested":{"k":true},"list":["p","q"]}`, "one"},
		"number exponent":        {"x", `{"a":"1","n":1e0,"nested":{"k":true},"list":["p","q"]}`, "one"},
		"nested extra key":       {"x", `{"a":"1","n":1,"nested":{"k":true,"z":1},"list":["p","q"]}`, ""},
		"nested missing key":     {"x", `{"a":"1","n":1,"nested":{},"list":["p","q"]}`, ""},
		"array longer":           {"x", `{"a":"1","n":1,"nested":{"k":true},"list":["p","q","r"]}`, ""},
		"array shorter":          {"x", `{"a":"1","n":1,"nested":{"k":true},"list":["p"]}`, ""},
		"array order":            {"x", `{"a":"1","n":1,"nested":{"k":true},"list":["q","p"]}`, ""},
		"string for number":      {"x", `{"a":"1","n":"1","nested":{"k":true},"list":["p","q"]}`, ""},
		"number for string":      {"x", `{"a":1,"n":1,"nested":{"k":true},"list":["p","q"]}`, ""},
		"different value":        {"x", `{"a":"2","n":1,"nested":{"k":true},"list":["p","q"]}`, ""},
		"missing key":            {"x", `{"a":"1"}`, ""},
		"null settings":          {"y", `null`, "empty"},
		"empty settings":         {"y", `{}`, "empty"},
		"absent settings":        {"y", ``, "empty"},
		"any object":             {"y", `{"anything":1}`, "empty"},
		"not an object":          {"y", `[1]`, ""},
		"scalar":                 {"y", `5`, ""},
		"broken":                 {"y", `{`, ""},
		"wide equal":             {"z", `{"big":100000}`, "wide"},
		"wide other spelling":    {"z", `{"big":1.0e5}`, "wide"},
		"huge exponent mismatch": {"z", `{"big":1e5000}`, ""},
		"huge text":              {"z", `{"big":` + strings.Repeat("9", 2000) + `}`, ""},
		"unknown adapter":        {"w", `{}`, ""},
	} {
		got := presetFor(list, tc.adapter, json.RawMessage(tc.settings))
		if (got == nil) != (tc.want == "") || got != nil && got.ID != tc.want {
			t.Fatalf("%s: matched %v, want %q", name, got, tc.want)
		}
	}
}

func TestPresetDerivationRefusesAmbiguity(t *testing.T) {
	list := []preset{
		{ID: "base", Adapter: "x", Settings: map[string]any{"a": "1"}},
		{ID: "wider", Adapter: "x", Settings: map[string]any{"a": "1", "b": "2"}},
	}
	if got := presetFor(list, "x", json.RawMessage(`{"a":"1","b":"2"}`)); got != nil {
		t.Fatalf("two presets match but %s was chosen", got.ID)
	}
	if got := presetFor(list, "x", json.RawMessage(`{"a":"1"}`)); got == nil || got.ID != "base" {
		t.Fatal("a single match was refused")
	}
	if got := presetFor(append(list, list[0]), "x", json.RawMessage(`{"a":"1"}`)); got != nil {
		t.Fatal("duplicate presets were not ambiguous")
	}
}

func TestAccountViewPresetAndProxy(t *testing.T) {
	list := presets()
	a := stateAccount(func(a *engine.AdminAccount) {
		a.Adapter = "openai-compat"
		a.Settings = json.RawMessage(`{"base_url":"https://api.deepseek.com/v1","plan":"deepseek","extra":true}`)
	})
	for _, set := range []bool{false, true} {
		a.ProxySet = set
		view := accountView(a, nil, list, stateNow)
		if view.Preset == nil || *view.Preset != "deepseek" || view.ProxySet != set {
			t.Fatalf("%+v", view)
		}
	}
	a.Settings = json.RawMessage(`{"base_url":"https://example.invalid"}`)
	if view := accountView(a, nil, list, stateNow); view.Preset != nil {
		t.Fatal("an unknown endpoint matched a preset")
	}
}

func TestAccountViewNormalizesWeightAndFillsLists(t *testing.T) {
	a := stateAccount(func(a *engine.AdminAccount) {
		a.Weight, a.Priority = 0, -4
		a.Limits.QueueWait = 90e9
	})
	view := accountView(a, nil, presets(), stateNow)
	if view.Weight != 1 || view.Priority != -4 || view.Limits.QueueWaitSeconds != 90 {
		t.Fatalf("%+v", view)
	}
	if view.Models == nil || view.ConfiguredModels == nil || view.ExcludeModels == nil || view.ModelCooldowns == nil {
		t.Fatal("a list is nil")
	}
}
