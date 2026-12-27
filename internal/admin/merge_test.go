package admin

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestMergePatchRFC7396(t *testing.T) {
	for _, example := range [][3]string{
		{`{"a":"b"}`, `{"a":"c"}`, `{"a":"c"}`},
		{`{"a":"b"}`, `{"b":"c"}`, `{"a":"b","b":"c"}`},
		{`{"a":"b"}`, `{"a":null}`, `{}`},
		{`{"a":"b","b":"c"}`, `{"a":null}`, `{"b":"c"}`},
		{`{"a":["b"]}`, `{"a":"c"}`, `{"a":"c"}`},
		{`{"a":"c"}`, `{"a":["b"]}`, `{"a":["b"]}`},
		{`{"a":{"b":"c"}}`, `{"a":{"b":"d","c":null}}`, `{"a":{"b":"d"}}`},
		{`{"a":[{"b":"c"}]}`, `{"a":[1]}`, `{"a":[1]}`},
		{`["a","b"]`, `["c","d"]`, `["c","d"]`},
		{`{"a":"b"}`, `["c"]`, `["c"]`},
		{`{"a":"foo"}`, `null`, `null`},
		{`{"a":"foo"}`, `"bar"`, `"bar"`},
		{`{"e":null}`, `{"a":1}`, `{"e":null,"a":1}`},
		{`[1,2]`, `{"a":"b","c":null}`, `{"a":"b"}`},
		{`{}`, `{"a":{"bb":{"ccc":null}}}`, `{"a":{"bb":{}}}`},
	} {
		var target, patch, want any
		for i, v := range []*any{&target, &patch, &want} {
			if err := json.Unmarshal([]byte(example[i]), v); err != nil {
				t.Fatal(err)
			}
		}
		if got := mergePatch(target, patch); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s + %s -> %v want %s", example[0], example[1], got, example[2])
		}
	}
}

func TestAccountPresetAndPatchFileContents(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	w := request(t, h, key, "POST", "/admin/v1/accounts/create", `{"account":"a","preset":"glm-coding","definition":{"models":["m"],"settings":{"base_url":"https://custom.example/v1","plan":null}}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	settings := doc["settings"].(map[string]any)
	if doc["preset"] != nil || doc["adapter"] != "openai-compat" || settings["base_url"] != "https://custom.example/v1" || settings["plan"] != nil {
		t.Fatal("preset merge failed")
	}
	h, key, f = accountWriteFixture(t, "update", "success")
	w = request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"models":["n"],"settings":{"remove":null,"array":["new"]},"proxy":null}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	b, err = os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	settings = doc["settings"].(map[string]any)
	if _, exists := settings["remove"]; exists {
		t.Fatal("merge did not remove field")
	}
	if settings["keep"] != true || !reflect.DeepEqual(settings["array"], []any{"new"}) || !reflect.DeepEqual(doc["models"], []any{"n"}) {
		t.Fatal("merge changed untouched fields or failed to replace array")
	}
}

func TestMiniMaxPresetCreateAndList(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	w := request(t, h, key, "GET", "/admin/v1/presets", "", nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var listed struct {
		Presets []preset `json:"presets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	seen := map[string]preset{}
	for _, p := range listed.Presets {
		seen[p.ID] = p
	}
	if !reflect.DeepEqual(seen["minimax-token"].Settings, map[string]any{"base_url": "https://api.minimax.cn/v1", "plan": "minimax-token"}) {
		t.Fatalf("unexpected minimax-token preset: %+v", seen["minimax-token"])
	}
	if !reflect.DeepEqual(seen["minimax-token-intl"].Settings, map[string]any{"base_url": "https://api.minimax.io/v1", "plan": "minimax-token"}) {
		t.Fatalf("unexpected minimax-token-intl preset: %+v", seen["minimax-token-intl"])
	}
	w = request(t, h, key, "POST", "/admin/v1/accounts/create", `{"account":"a","preset":"minimax-token","definition":{"models":["MiniMax-M2"]}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["adapter"] != "openai-compat" || !reflect.DeepEqual(doc["settings"], map[string]any{"base_url": "https://api.minimax.cn/v1", "plan": "minimax-token"}) {
		t.Fatalf("unexpected written account: %s", b)
	}
}

func TestKimiCodePresetCreateAndList(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	w := request(t, h, key, "GET", "/admin/v1/presets", "", nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var listed struct {
		Presets []preset `json:"presets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	seen := map[string]preset{}
	for _, p := range listed.Presets {
		if _, dup := seen[p.ID]; dup {
			t.Fatalf("preset %s is listed twice", p.ID)
		}
		seen[p.ID] = p
	}
	if !reflect.DeepEqual(seen["kimi-code"].Settings, map[string]any{"base_url": "https://api.kimi.com/coding/v1", "plan": "kimi-code"}) {
		t.Fatalf("unexpected kimi-code preset: %+v", seen["kimi-code"])
	}
	if !reflect.DeepEqual(seen["kimi-code-intl"].Settings, map[string]any{"base_url": "https://api.kimi.ai/coding/v1", "plan": "kimi-code"}) {
		t.Fatalf("unexpected kimi-code-intl preset: %+v", seen["kimi-code-intl"])
	}
	if seen["kimi-code"].Adapter != "openai-compat" || seen["kimi-code-intl"].Adapter != "openai-compat" || seen["kimi-code"].Description == "" || seen["kimi-code-intl"].Description == "" {
		t.Fatalf("unexpected kimi presets: %+v %+v", seen["kimi-code"], seen["kimi-code-intl"])
	}
	w = request(t, h, key, "POST", "/admin/v1/accounts/create", `{"account":"a","preset":"kimi-code","definition":{"models":["k3.1-pro"]}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["adapter"] != "openai-compat" || !reflect.DeepEqual(doc["settings"], map[string]any{"base_url": "https://api.kimi.com/coding/v1", "plan": "kimi-code"}) {
		t.Fatalf("unexpected written account: %s", b)
	}
}
