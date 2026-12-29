package store

import (
	"slices"
	"strings"
	"unicode/utf8"
)

var reservedUsernames = []string{
	"admin-bootstrap",
	"all",
	"me",
	"my",
	"none",
	"system",
}

func ValidateUsername(name string) error {
	if len(name) < 3 || len(name) > 32 {
		return ErrInvalidUsername
	}
	if name[0] < 'a' || name[0] > 'z' {
		return ErrInvalidUsername
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return ErrInvalidUsername
		}
	}
	if slices.Contains(reservedUsernames, name) {
		return ErrInvalidUsername
	}
	return nil
}

func ValidatePassword(password string) error {
	if !utf8.ValidString(password) {
		return ErrInvalidPassword
	}
	n := utf8.RuneCountInString(password)
	if n < 8 || n > 128 {
		return ErrInvalidPassword
	}
	return nil
}

func ValidateTokenName(name string) error {
	if !validLabel(name) {
		return ErrInvalidTokenName
	}
	return nil
}

func ValidateKeyName(name string) error {
	if !validLabel(name) {
		return ErrInvalidKeyName
	}
	return nil
}

func validLabel(name string) bool {
	n := utf8.RuneCountInString(name)
	return utf8.ValidString(name) && strings.TrimSpace(name) == name && n >= 1 && n <= 128
}

func ValidateRole(role Role) error {
	if role != RoleAdmin && role != RoleMember {
		return ErrInvalidRole
	}
	return nil
}
