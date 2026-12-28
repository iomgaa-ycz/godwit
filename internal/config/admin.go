package config

import "slices"

type Admin struct {
	StateDir       string    `yaml:"state_dir"`
	AllowRemote    bool      `yaml:"allow_remote"`
	TrustedProxies *[]string `yaml:"trusted_proxies"`
}

func SameAdmin(a, b *Admin) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.StateDir != b.StateDir || a.AllowRemote != b.AllowRemote {
		return false
	}
	if a.TrustedProxies == nil || b.TrustedProxies == nil {
		return a.TrustedProxies == b.TrustedProxies
	}
	return slices.Equal(*a.TrustedProxies, *b.TrustedProxies)
}
