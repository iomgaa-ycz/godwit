package admin

import (
	"bytes"
	"encoding/json"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

type lowBalance struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type preset struct {
	ID              string         `json:"id"`
	Adapter         string         `json:"adapter"`
	Description     string         `json:"description"`
	Settings        map[string]any `json:"settings"`
	Auth            string         `json:"auth"`
	Metering        string         `json:"metering"`
	SuggestedModels []string       `json:"suggested_models"`
	TopUpURL        *string        `json:"top_up_url"`
	LowBalance      *lowBalance    `json:"low_balance"`
	Group           string         `json:"group"`
}

func presets() []preset {
	plan := func(id, adapter, description string, settings map[string]any, metering string, models ...string) preset {
		return preset{ID: id, Adapter: adapter, Description: description, Settings: settings, Auth: "key", Metering: metering, SuggestedModels: append([]string{}, models...), Group: "plan"}
	}
	payg := func(id, adapter, description string, settings map[string]any, models ...string) preset {
		return preset{ID: id, Adapter: adapter, Description: description, Settings: settings, Auth: "key", Metering: "none", SuggestedModels: append([]string{}, models...), Group: "payg"}
	}
	deepseek := payg("deepseek", "openai-compat", "DeepSeek", map[string]any{"base_url": "https://api.deepseek.com/v1", "plan": "deepseek"}, "deepseek-v4-pro")
	topUp := "https://platform.deepseek.com/top_up"
	deepseek.Metering, deepseek.TopUpURL, deepseek.LowBalance = "balance", &topUp, &lowBalance{Amount: "100", Currency: "CNY"}
	return []preset{
		plan("glm-coding", "openai-compat", "GLM Coding Plan", map[string]any{"base_url": "https://open.bigmodel.cn/api/coding/paas/v4", "plan": "glm-coding"}, "quota", "glm-5.3"),
		plan("glm-coding-intl", "openai-compat", "GLM Coding Plan international", map[string]any{"base_url": "https://api.z.ai/api/coding/paas/v4", "plan": "glm-coding"}, "quota", "glm-5.3"),
		plan("minimax-token", "openai-compat", "MiniMax Token Plan", map[string]any{"base_url": "https://api.minimax.cn/v1", "plan": "minimax-token"}, "quota", "MiniMax-M3"),
		plan("minimax-token-intl", "openai-compat", "MiniMax Token Plan international", map[string]any{"base_url": "https://api.minimax.io/v1", "plan": "minimax-token"}, "quota", "MiniMax-M3"),
		payg("openai", "openai-compat", "OpenAI", map[string]any{"base_url": "https://api.openai.com/v1"}),
		deepseek,
		plan("kimi-code", "openai-compat", "Kimi Code", map[string]any{"base_url": "https://api.kimi.com/coding/v1", "plan": "kimi-code"}, "quota", "kimi-k3.1-pro"),
		plan("kimi-code-intl", "openai-compat", "Kimi Code international", map[string]any{"base_url": "https://api.kimi.ai/coding/v1", "plan": "kimi-code"}, "quota", "kimi-k3.1-pro"),
		payg("qwen", "openai-compat", "Qwen international", map[string]any{"base_url": "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"}, "qwen3-coder-plus"),
		payg("qwen-cn", "openai-compat", "Qwen China", map[string]any{"base_url": "https://dashscope.aliyuncs.com/compatible-mode/v1"}, "qwen3-coder-plus"),
		plan("qwen-token-plan", "openai-compat", "Qwen Token Plan", map[string]any{"base_url": "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1"}, "none", "qwen3-coder-plus"),
		plan("bailian-token-plan", "openai-compat", "Bailian Token Plan", map[string]any{"base_url": "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1"}, "none", "qwen3-coder-plus"),
		payg("anthropic", "anthropic", "Anthropic", map[string]any{"base_url": "https://api.anthropic.com"}),
		{ID: "codex", Adapter: "codex", Description: "ChatGPT Codex", Settings: map[string]any{}, Auth: "device_code", Metering: "quota", SuggestedModels: []string{"gpt-5.5-codex"}, Group: "login"},
	}
}

var decimalText = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func decimal(text string) (*big.Rat, bool) {
	if len(text) > maxNumberText || !decimalText.MatchString(text) {
		return nil, false
	}
	return new(big.Rat).SetString(text)
}

func jsonSubset(want, have map[string]any) bool {
	for key, value := range want {
		other, ok := have[key]
		if !ok || !sameJSON(value, other) {
			return false
		}
	}
	return true
}

const (
	maxNumberText = 1024
	maxExponent   = 1000
)

func ratOf(n json.Number) (*big.Rat, bool) {
	text := string(n)
	if len(text) > maxNumberText {
		return nil, false
	}
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		exponent, err := strconv.Atoi(text[i+1:])
		if err != nil || exponent > maxExponent || exponent < -maxExponent {
			return nil, false
		}
	}
	return new(big.Rat).SetString(text)
}

func sameNumber(a, b json.Number) bool {
	x, okx := ratOf(a)
	y, oky := ratOf(b)
	if !okx || !oky {
		return a == b
	}
	return x.Cmp(y) == 0
}

func sameJSON(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		return jsonSubset(a, b)
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !sameJSON(a[i], b[i]) {
				return false
			}
		}
		return true
	case json.Number:
		b, ok := b.(json.Number)
		return ok && sameNumber(a, b)
	case string:
		b, ok := b.(string)
		return ok && a == b
	case bool:
		b, ok := b.(bool)
		return ok && a == b
	case nil:
		return b == nil
	}
	return false
}

func normalizedSettings(value map[string]any) (map[string]any, bool) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	return settingsObject(raw)
}

func settingsObject(raw []byte) (map[string]any, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return map[string]any{}, true
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if decoder.Decode(&object) != nil || object == nil {
		return nil, false
	}
	return object, true
}

func presetFor(list []preset, adapter string, settings json.RawMessage) *preset {
	have, ok := settingsObject(settings)
	if !ok {
		return nil
	}
	var found *preset
	for i := range list {
		if list[i].Adapter != adapter {
			continue
		}
		want, ok := normalizedSettings(list[i].Settings)
		if !ok || !jsonSubset(want, have) {
			continue
		}
		if found != nil {
			return nil
		}
		found = &list[i]
	}
	return found
}
