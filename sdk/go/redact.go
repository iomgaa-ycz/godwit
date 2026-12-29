package godwit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	redacted      = "[REDACTED]"
	bodyTextLimit = 2048
	bodyTextHead  = 1022
	bodyTextTail  = 1023
)

type redactor struct {
	replace func(string) string
	extend  func([]string) *redactor
}

func newRedactor(secrets ...string) *redactor {
	stored := slices.Clone(secrets)
	var forms []string
	for _, secret := range stored {
		if secret != "" {
			forms = append(forms, secretForms(secret)...)
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	pairs := make([]string, 0, 2*len(forms))
	for _, form := range forms {
		pairs = append(pairs, form, redacted)
	}
	replacer := strings.NewReplacer(pairs...)
	return &redactor{
		replace: replacer.Replace,
		extend: func(extra []string) *redactor {
			return newRedactor(append(slices.Clone(stored), extra...)...)
		},
	}
}

func (r *redactor) with(secrets []string) *redactor {
	if len(secrets) == 0 {
		return r
	}
	return r.extend(secrets)
}

func (r *redactor) text(value string) string {
	return r.replace(strings.ToValidUTF8(value, string(utf8.RuneError)))
}

func (r *redactor) body(body []byte) string {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) == nil {
		if _, err := decoder.Token(); err == io.EOF {
			changed := false
			value = r.clean(value, &changed)
			if changed {
				if encoded, err := encodeJSON(value); err == nil {
					body = encoded
				}
			}
		}
	}
	return r.text(string(body))
}

func (r *redactor) clean(value any, changed *bool) any {
	switch typed := value.(type) {
	case string:
		safe := r.text(typed)
		*changed = *changed || safe != typed
		return safe
	case []any:
		for index, item := range typed {
			typed[index] = r.clean(item, changed)
		}
	case map[string]any:
		safe := make(map[string]any, len(typed))
		for key, item := range typed {
			safe[r.clean(key, changed).(string)] = r.clean(item, changed)
		}
		return safe
	}
	return value
}

func secretForms(secret string) []string {
	forms := []string{secret, percentEncode(secret), url.QueryEscape(secret), url.PathEscape(secret)}
	if quoted, err := encodeJSON(secret); err == nil {
		inner := string(quoted[1 : len(quoted)-1])
		forms = append(forms, inner, escapeNonASCII(inner))
	}
	if quoted, err := json.Marshal(secret); err == nil {
		forms = append(forms, string(quoted[1:len(quoted)-1]))
	}
	return forms
}

func percentEncode(value string) string {
	var encoded strings.Builder
	for _, b := range []byte(value) {
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("-_.~", b) >= 0 {
			encoded.WriteByte(b)
		} else {
			fmt.Fprintf(&encoded, "%%%02X", b)
		}
	}
	return encoded.String()
}

func escapeNonASCII(value string) string {
	var escaped strings.Builder
	for _, r := range value {
		if r < utf8.RuneSelf {
			escaped.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&escaped, `\u%04x`, unit)
		}
	}
	return escaped.String()
}

func encodeJSON(value any) ([]byte, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("encode JSON: %w", err)
	}
	return bytes.TrimSuffix(encoded.Bytes(), []byte("\n")), nil
}

func shorten(text string) string {
	if utf8.RuneCountInString(text) <= bodyTextLimit {
		return text
	}
	runes := []rune(text)
	return string(runes[:bodyTextHead]) + "\n…\n" + string(runes[len(runes)-bodyTextTail:])
}
