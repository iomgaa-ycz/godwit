package redact

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestErrorTextQuotedAPIKeyValues(t *testing.T) {
	for _, value := range []string{
		"synthetic remaining-material",
		"synthetic,remaining-material",
		"synthetic;remaining-material",
		"synthetic}remaining-material",
		"synthetic\"remaining-material",
		"synthetic\\\"remaining-material",
	} {
		input, err := json.Marshal(map[string]string{"api_key": value})
		if err != nil {
			t.Fatal(err)
		}
		if got := ErrorText(string(input), nil, 500); got != `{"api_key":"[redacted]"}` {
			t.Errorf("quoted value: %q", got)
		}
	}
	for _, input := range []string{
		`api_key: 'synthetic remaining-material' tail`,
		`api_key: 'synthetic\'remaining-material' tail`,
		`api_key: "synthetic remaining-material`,
	} {
		if got := ErrorText(input, nil, 500); strings.Contains(got, "remaining-material") {
			t.Errorf("quoted value suffix survived: %q", got)
		}
	}
	for _, delimiter := range []string{" ", ",", ";", "}", ")", "]"} {
		if got := ErrorText("api_key: synthetic"+delimiter+"tail", nil, 500); got != "api_key: [redacted]"+delimiter+"tail" {
			t.Errorf("unquoted delimiter %q: %q", delimiter, got)
		}
	}
}

func TestErrorTextCredentialFormsAcrossCutoff(t *testing.T) {
	for _, punctuation := range []string{"&", ";", ",", "(", "'", " ", `"`, "界"} {
		t.Run(punctuation, func(t *testing.T) {
			value := "synthetic" + punctuation + "remaining-material"
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			forms := KeyForms(contract.NewCredential([]byte(value)))
			for _, form := range []string{value, url.QueryEscape(value), string(encoded[1 : len(encoded)-1])} {
				for offset := 1; offset < len(form); offset++ {
					source := "before " + strings.Repeat(" ", 8185-offset) + form + " after"
					if got := ErrorText(source, forms, 500); got != "before" {
						t.Fatalf("offset %d retained a fragment: %q", offset, got)
					}
				}
			}
		})
	}
}

func TestErrorTextOverlappingMaterialsAtCutoff(t *testing.T) {
	for _, forms := range [][]string{{"first-second", "second-third"}, {"second-third", "first-second"}} {
		if got := ErrorText("before "+strings.Repeat(" ", 8171)+"first-second-third", forms, 500); got != "before" {
			t.Fatalf("overlapping material survived: %q", got)
		}
	}
}

func TestErrorTextUnclosedQuotedValueAtCutoff(t *testing.T) {
	for _, quote := range []string{`"`, "'"} {
		input := strings.Repeat(" ", 8160) + "api_key: " + quote + "synthetic remaining-material" + quote + " after"
		if got := ErrorText(input, nil, 500); got != "api_key: "+quote+"[redacted]" {
			t.Fatalf("unclosed quoted value survived: %q", got)
		}
	}
}

func TestErrorTextCredentialBoundary(t *testing.T) {
	const value = "synthetic-boundary-material"
	forms := KeyForms(contract.NewCredential([]byte(value)))
	for _, tc := range []struct {
		name, input, want string
	}{
		{"whitespace", strings.Repeat(" ", 8180) + value, ""},
		{"quoted", strings.Repeat(" ", 8179) + `"` + value + `"`, `"`},
		{"no delimiter", strings.Repeat("x", 8180) + value, strings.Repeat("x", 8180)},
		{"short text", "before " + value + " after", "before [key redacted] after"},
		{"exact prefix", strings.Repeat("x", 8192), strings.Repeat("x", 8192)},
		{"long text without materials", strings.Repeat("x", 8200), strings.Repeat("x", 8192)},
		{"complete material", "before " + value + strings.Repeat(" ", 8192), "before [key redacted]"},
		{"material ends at cutoff", strings.Repeat(" ", 8192-len(value)) + value + "tail", "[key redacted]"},
		{"material starts at cutoff", strings.Repeat("x", 8192) + value, strings.Repeat("x", 8192)},
		{"unicode whitespace", strings.Repeat("x", 8177) + "\u2003" + value, strings.Repeat("x", 8177)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ErrorText(tc.input, forms, 9000); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, delimiter := range []string{`"`, "'", ",", ";", "(", ")", "[", "]", "{", "}", "&"} {
		input := strings.Repeat("x", 8179) + delimiter + value
		if got := ErrorText(input, forms, 9000); got != strings.Repeat("x", 8179)+delimiter {
			t.Errorf("delimiter %q retained a fragment", delimiter)
		}
	}
}
