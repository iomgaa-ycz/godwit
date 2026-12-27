package contract

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"
)

type Caller struct {
	Tenant string
	KeyID  string
	Group  string

	Tags map[string]string

	DirectKey bool
}

const TagProject = "project"

const reservedProject = "none"

const (
	maxTags        = 50
	maxTagKeyLen   = 256
	maxTagValueLen = 512
)

var tagKey = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func ValidateTags(tags map[string]string) error {
	if len(tags) > maxTags {
		return fmt.Errorf("%d tags, at most %d allowed", len(tags), maxTags)
	}
	for _, k := range slices.Sorted(maps.Keys(tags)) {
		if len(k) == 0 || len(k) > maxTagKeyLen || !tagKey.MatchString(k) {
			return fmt.Errorf("tag key %s: keys are 1 to %d bytes of letters, digits, '.', '_' and '-'", shownKey(k), maxTagKeyLen)
		}
		if n := utf8.RuneCountInString(tags[k]); n > maxTagValueLen {
			return fmt.Errorf("value of tag %s is %d characters, at most %d allowed", shownKey(k), n, maxTagValueLen)
		}
		if k == TagProject && tags[k] == reservedProject {
			return fmt.Errorf("value of tag %s is reserved", shownKey(k))
		}
	}
	return nil
}

const maxTagKeyShown = 64

func shownKey(k string) string {
	if len(k) <= maxTagKeyShown {
		return strconv.Quote(k)
	}
	cut := maxTagKeyShown
	for cut > 0 && !utf8.RuneStart(k[cut]) {
		cut--
	}
	return strconv.Quote(k[:cut]) + " (" + strconv.Itoa(len(k)) + " bytes, cut)"
}
