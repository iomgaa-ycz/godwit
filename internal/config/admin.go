package config

import (
	"errors"
	"os"
	"slices"
	"strings"
)

type Admin struct {
	SecretEnv      string    `yaml:"secret_env"`
	AllowRemote    bool      `yaml:"allow_remote"`
	TrustedProxies *[]string `yaml:"trusted_proxies"`
}

func (a Admin) Secret() (string, error) {
	value, ok := os.LookupEnv(a.SecretEnv)
	if a.SecretEnv == "" || !ok || value == "" || strings.TrimSpace(value) != value || len(value) < 32 {
		return "", errors.New("admin.secret_env must name an environment variable holding at least 32 bytes without surrounding whitespace; write the variable's name there, not the key itself")
	}
	return value, nil
}

func SameAdmin(a, b *Admin) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.SecretEnv != b.SecretEnv || a.AllowRemote != b.AllowRemote {
		return false
	}
	if a.TrustedProxies == nil || b.TrustedProxies == nil {
		return a.TrustedProxies == b.TrustedProxies
	}
	return slices.Equal(*a.TrustedProxies, *b.TrustedProxies)
}
