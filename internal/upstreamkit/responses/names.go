package responses

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var safeName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func ToolName(name string) string {
	if safeName.MatchString(name) {
		return name
	}
	var b strings.Builder
	for _, c := range name {
		if c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			b.WriteRune(c)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if len(s) > 55 {
		s = s[:55]
	}
	h := sha256.Sum256([]byte(name))
	return s + "_" + hex.EncodeToString(h[:4])
}
