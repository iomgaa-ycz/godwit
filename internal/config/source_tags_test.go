package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSourceTagsAccepted(t *testing.T) {
	longest := "a" + strings.Repeat("z", 63)
	for _, tc := range []struct {
		fields string
		want   []string
	}{
		{``, nil},
		{`"source_tags":null`, nil},
		{`"source_tags":[]`, nil},
		{`"template":true,"source_tags":[]`, nil},
		{`"template":true,"source_tags":null`, nil},
		{`"source_tags":["vip","standard","0","a_b-c"]`, []string{"vip", "standard", "0", "a_b-c"}},
		{`"source_tags":["` + longest + `"]`, []string{longest}},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			for name, a := range wdAccounts(t, wdBody(tc.fields)) {
				if !slices.Equal(a.SourceTags, tc.want) {
					t.Errorf("%s: %q, want %q", name, a.SourceTags, tc.want)
				}
			}
		})
	}
}

func TestSourceTagsRejected(t *testing.T) {
	for _, tc := range []struct {
		fields  string
		want    error
		message string
	}{
		{`"source_tags":[""]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":[null]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":[" vip"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["vip "]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["vip\n"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["VIP"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["-vip"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["_vip"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["a.b"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["` + strings.Repeat("a", 65) + `"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":["vip","standard","vip"]`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":"vip"`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":{"vip":true}`, ErrSourceTags, "source_tags: invalid"},
		{`"source_tags":[1]`, ErrSourceTags, "source_tags: invalid"},
		{`"template":true,"source_tags":["vip"]`, ErrSourceTagsOnTemplate, "source_tags: forbidden for template"},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			for name, err := range wdPaths(t, wdBody(tc.fields)) {
				if !errors.Is(err, tc.want) {
					t.Fatalf("%s: %v, want %v", name, err, tc.want)
				}
			}
			_, err := ParseAccountBytes("a", []byte(wdBody(tc.fields)))
			var invalid *AccountValidationError
			if !errors.As(err, &invalid) || invalid.Message != tc.message {
				t.Fatalf("write: %v, want message %q", err, tc.message)
			}
		})
	}
}
