package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

func mergePatch(target, patch any) any {
	object, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	base, ok := target.(map[string]any)
	if !ok {
		base = map[string]any{}
	}
	for key, value := range object {
		if value == nil {
			delete(base, key)
		} else {
			base[key] = mergePatch(base[key], value)
		}
	}
	return base
}

func decodeObject(raw []byte) (map[string]any, error) {
	var object map[string]any

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, fmt.Errorf("decode object: %w", err)
	}
	return object, nil
}

func ambiguousNames(value any) bool {
	switch value := value.(type) {
	case map[string]any:
		seen := make([]string, 0, len(value))
		for name, child := range value {
			for _, prior := range seen {
				if strings.EqualFold(name, prior) {
					return true
				}
			}
			seen = append(seen, name)
			if ambiguousNames(child) {
				return true
			}
		}
	case []any:
		for _, child := range value {
			if ambiguousNames(child) {
				return true
			}
		}
	}
	return false
}
