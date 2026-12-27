package contract_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func tags(n int) map[string]string {
	m := make(map[string]string, n)
	for i := range n {
		m[fmt.Sprintf("k%02d", i)] = "v"
	}
	return m
}

func TestValidateTagsAccepts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		m    map[string]string
	}{
		{"nil", nil},
		{"empty", map[string]string{}},
		{"50 entries", tags(50)},
		{"key of one byte", map[string]string{"a": "v"}},
		{"key of 256 bytes", map[string]string{strings.Repeat("a", 256): "v"}},
		{"every allowed character in a key", map[string]string{"Az09._-": "v"}},
		{"project", map[string]string{"project": "p1"}},
		{"empty value", map[string]string{"k": ""}},

		{"value of 512 Chinese characters", map[string]string{"k": strings.Repeat("中", 512)}},
		{"value of 512 ASCII characters", map[string]string{"k": strings.Repeat("a", 512)}},

		{"value of 512 four-byte characters", map[string]string{"k": strings.Repeat("\U0001F600", 512)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := contract.ValidateTags(tc.m); err != nil {
				t.Errorf("ValidateTags = %v, want nil", err)
			}
		})
	}
}

func TestValidateTagsRejects(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		m    map[string]string
	}{
		{"51 entries", tags(51)},
		{"empty key", map[string]string{"": "v"}},
		{"key with a space", map[string]string{"a b": "v"}},
		{"key with a slash", map[string]string{"a/b": "v"}},
		{"key with an equals sign", map[string]string{"a=b": "v"}},
		{"key with a colon", map[string]string{"a:b": "v"}},
		{"key with a non-ASCII letter", map[string]string{"名字": "v"}},
		{"key with a newline", map[string]string{"a\nb": "v"}},
		{"key with a trailing newline", map[string]string{"a\n": "v"}},
		{"key of 257 bytes", map[string]string{strings.Repeat("a", 257): "v"}},
		{"value of 513 Chinese characters", map[string]string{"k": strings.Repeat("中", 513)}},
		{"value of 513 ASCII characters", map[string]string{"k": strings.Repeat("a", 513)}},
		{"value of 513 four-byte characters", map[string]string{"k": strings.Repeat("\U0001F600", 513)}},
		{"one bad entry among good ones", func() map[string]string {
			m := tags(10)
			m["bad key"] = "v"
			return m
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := contract.ValidateTags(tc.m); err == nil {
				t.Errorf("ValidateTags accepted %d entries", len(tc.m))
			}
		})
	}
}

func TestValidateTagsErrorIsStableAndHidesValues(t *testing.T) {
	t.Parallel()
	m := map[string]string{"b c": "v", "a b": "v", "c d": "v"}
	var first string
	for i := range 30 {
		err := contract.ValidateTags(m)
		if err == nil {
			t.Fatal("ValidateTags accepted bad keys")
		}
		if i == 0 {
			first = err.Error()
			if !strings.Contains(first, `"a b"`) {
				t.Errorf("error %q does not name the first bad key, a b", first)
			}
			continue
		}
		if err.Error() != first {
			t.Fatalf("error changed between calls: %q then %q", first, err.Error())
		}
	}

	long := strings.Repeat("secret-value-", 60)
	err := contract.ValidateTags(map[string]string{"k": long})
	if err == nil {
		t.Fatal("ValidateTags accepted a value of 780 characters")
	}
	if strings.Contains(err.Error(), "secret-value") {
		t.Errorf("the error prints the value: %q", err.Error())
	}
	if !strings.Contains(err.Error(), `"k"`) {
		t.Errorf("the error does not name the key: %q", err.Error())
	}
}

func TestValidateTagsErrorCutsALongKey(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 257)
	err := contract.ValidateTags(map[string]string{long: "v"})
	if err == nil {
		t.Fatal("ValidateTags accepted a key of 257 bytes")
	}
	msg := err.Error()
	if !strings.Contains(msg, strings.Repeat("a", 64)) || strings.Contains(msg, strings.Repeat("a", 65)) {
		t.Errorf("the error does not show exactly the first 64 bytes of the key: %q", msg)
	}
	if !strings.Contains(msg, "257") {
		t.Errorf("the error does not say how long the key is: %q", msg)
	}

	wide := strings.Repeat("中", 100)
	err = contract.ValidateTags(map[string]string{wide: "v"})
	if err == nil {
		t.Fatal("ValidateTags accepted a key of Chinese characters")
	}
	msg = err.Error()
	if !utf8.ValidString(msg) {
		t.Errorf("the error is not valid UTF-8: %q", msg)
	}
	if !strings.Contains(msg, strings.Repeat("中", 21)) || strings.Contains(msg, strings.Repeat("中", 22)) {
		t.Errorf("the error does not show 21 characters of the key: %q", msg)
	}
	if strings.Contains(msg, `\x`) {
		t.Errorf("the cut split a character: %q", msg)
	}

	err = contract.ValidateTags(map[string]string{strings.Repeat("b", 256): strings.Repeat("v", 513)})
	if err == nil {
		t.Fatal("ValidateTags accepted a value of 513 characters")
	}
	if strings.Contains(err.Error(), strings.Repeat("b", 65)) || !strings.Contains(err.Error(), strings.Repeat("b", 64)) {
		t.Errorf("the error does not cut the key of a too long value: %q", err)
	}
}

func TestTagProject(t *testing.T) {
	t.Parallel()
	if contract.TagProject != "project" {
		t.Errorf("TagProject = %q, want project", contract.TagProject)
	}
	if err := contract.ValidateTags(map[string]string{contract.TagProject: "p1"}); err != nil {
		t.Errorf("ValidateTags rejected the project tag: %v", err)
	}
}

func TestValidateTagsRejectsReservedProject(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		m    map[string]string
	}{
		{"alone", map[string]string{"project": "none"}},
		{"beside another tag", map[string]string{"team": "fake-sentinel-team", "project": "none"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var first string
			for i := range 30 {
				err := contract.ValidateTags(tc.m)
				if err == nil {
					t.Fatal("ValidateTags accepted project=none")
				}
				if i == 0 {
					first = err.Error()
					for _, want := range []string{`"project"`, "reserved"} {
						if !strings.Contains(first, want) {
							t.Errorf("error %q lacks %q", first, want)
						}
					}
					for _, hidden := range []string{"none", "fake-sentinel-team"} {
						if strings.Contains(first, hidden) {
							t.Errorf("error %q prints the value %q", first, hidden)
						}
					}
					continue
				}
				if err.Error() != first {
					t.Fatalf("error changed between calls: %q then %q", first, err.Error())
				}
			}
		})
	}

	err := contract.ValidateTags(map[string]string{"project": "none", "a b": "fake-sentinel-team"})
	if err == nil || !strings.Contains(err.Error(), `"a b"`) || strings.Contains(err.Error(), "fake-sentinel-team") {
		t.Errorf("a bad key sorting first: %v", err)
	}
	err = contract.ValidateTags(map[string]string{"project": "none", "z z": "fake-sentinel-team"})
	if err == nil || !strings.Contains(err.Error(), `"project"`) || strings.Contains(err.Error(), "fake-sentinel-team") {
		t.Errorf("a bad key sorting last: %v", err)
	}
}

func TestValidateTagsKeepsOtherProjectValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		m    map[string]string
	}{
		{"None", map[string]string{"project": "None"}},
		{"NONE", map[string]string{"project": "NONE"}},
		{"none-x", map[string]string{"project": "none-x"}},
		{"nonexistent", map[string]string{"project": "nonexistent"}},
		{"tilde alone", map[string]string{"project": "~"}},
		{"tilde prefix", map[string]string{"project": "~x"}},
		{"empty", map[string]string{"project": ""}},
		{"ordinary", map[string]string{"project": "p1"}},
		{"white space around", map[string]string{"project": " none "}},
		{"team none", map[string]string{"team": "none"}},
		{"dotted key none", map[string]string{"project.x": "none"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := contract.ValidateTags(tc.m); err != nil {
				t.Errorf("ValidateTags = %v, want nil", err)
			}
		})
	}
}
