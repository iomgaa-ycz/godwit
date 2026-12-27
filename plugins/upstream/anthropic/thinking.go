package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const classifierRoom = 2048

func number(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

var claudeLine = regexp.MustCompile(`(?:^|[^a-z0-9])(?:claude-)?(opus|sonnet|haiku|fable|mythos)-(\d{1,2})(?:[-.](\d{1,2}))?(?:[^0-9]|$)`)

type thinkingOff int

const (
	offUnknown thinkingOff = iota
	offTaken
	offUpToHigh
	offBetweenTools
	offNever
)

func thinkingOffOf(model string) thinkingOff {
	m := claudeLine.FindStringSubmatch(strings.ToLower(model))
	if m == nil {
		return offUnknown
	}
	major := number(m[2])
	minor := number(m[3])
	family := m[1]
	switch {
	case family == "fable" || family == "mythos":
		if major == 5 {
			return offNever
		}
	case major < 5:
		return offTaken
	case major == 5 && minor == 0:
		if family == "opus" {
			return offUpToHigh
		}
		return offTaken
	case major == 5 && minor == 5:
		switch family {
		case "sonnet":
			return offBetweenTools
		case "opus":
			return offNever
		case "haiku":
			return offUpToHigh
		}
	}
	return offUnknown
}

func thinkingOffAsTaken(body []byte, path string) ([]byte, error) {
	t := gjson.GetBytes(body, "thinking.type").String()
	if t != "disabled" && t != "between_tools" {
		return body, nil
	}
	model := gjson.GetBytes(body, "model").String()
	if model == "" {
		model = path
	}
	rule := thinkingOffOf(model)
	effort := gjson.GetBytes(body, "output_config.effort").String()
	aboveHigh := effort == "xhigh" || effort == "max"
	var thinking map[string]any
	effortTo := ""
	switch rule {
	case offTaken:
		if t == "disabled" {
			return body, nil
		}
		thinking = map[string]any{"type": "disabled"}
	case offUpToHigh:
		if t == "disabled" && !aboveHigh {
			return body, nil
		}
		thinking = map[string]any{"type": "disabled"}
		if aboveHigh {
			effortTo = "high"
		}
	case offBetweenTools:
		if th := gjson.GetBytes(body, "thinking"); t == "between_tools" && len(th.Map()) == 1 && !aboveHigh {
			return body, nil
		}
		thinking = map[string]any{"type": "between_tools"}
		if aboveHigh {
			effortTo = "high"
		}
	case offNever:
		if effort == "" {
			effortTo = "low"
		}
	default:
		return body, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var q map[string]any
	if err := dec.Decode(&q); err != nil {
		return nil, fmt.Errorf("decode thinking request: %w", err)
	}
	if thinking != nil {
		q["thinking"] = thinking
	} else {
		delete(q, "thinking")
		if n := gjson.GetBytes(body, "max_tokens").Int(); n > 0 && n < classifierRoom {
			q["max_tokens"] = n + classifierRoom
		}
	}
	if effortTo != "" {
		oc, _ := q["output_config"].(map[string]any)
		if oc == nil {
			oc = map[string]any{}
		}
		oc["effort"] = effortTo
		q["output_config"] = oc
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(q); err != nil {
		return nil, fmt.Errorf("encode thinking request: %w", err)
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func samplingRefused(model string) bool {
	m := claudeLine.FindStringSubmatch(strings.ToLower(model))
	if m == nil {
		return false
	}
	major := number(m[2])
	minor := number(m[3])
	switch m[1] {
	case "fable", "mythos":
		return major == 5
	case "opus":
		return major == 4 && minor >= 7 || major == 5 && (minor == 0 || minor == 5)
	case "sonnet":
		return major == 5 && (minor == 0 || minor == 5)
	case "haiku":
		return major == 5 && minor == 5
	}
	return false
}

func samplingAsTaken(body []byte, path string) ([]byte, error) {
	if !hasSampling(body) {
		return body, nil
	}
	model := gjson.GetBytes(body, "model").String()
	if model == "" {
		model = path
	}
	if !samplingRefused(model) {
		return body, nil
	}
	for _, field := range []string{"temperature", "top_p", "top_k"} {
		var err error
		body, err = sjson.DeleteBytes(body, field)
		if err != nil {
			return nil, fmt.Errorf("remove sampling parameter: %w", err)
		}
	}
	return body, nil
}

func hasSampling(body []byte) bool {
	r := gjson.GetManyBytes(body, "temperature", "top_p", "top_k")
	return r[0].Exists() || r[1].Exists() || r[2].Exists()
}
