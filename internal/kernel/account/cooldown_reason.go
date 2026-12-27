package account

import "slices"

const CooldownReasonOther = "other"

var cooldownReasonWords = []string{"rate_limit", "quota", "source_dead", "translation", "model_unserved"}

func CooldownReasonClass(reason string) string {
	if slices.Contains(cooldownReasonWords, reason) {
		return reason
	}
	return CooldownReasonOther
}
