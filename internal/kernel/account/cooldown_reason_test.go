package account

import "testing"

func TestCooldownReasonClass(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"rate_limit", "rate_limit"},
		{"quota", "quota"},
		{"source_dead", "source_dead"},
		{"translation", "translation"},
		{"model_unserved", "model_unserved"},
		{"", "other"},
		{"other", "other"},
		{"Rate_Limit", "other"},
		{"fake-reason-word", "other"},
	} {
		if got := CooldownReasonClass(tc.in); got != tc.want {
			t.Errorf("CooldownReasonClass(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
