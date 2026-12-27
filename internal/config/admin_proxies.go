package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"gopkg.in/yaml.v3"
)

var defaultTrustedProxies = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

func parseProxyEntry(entry string) (netip.Prefix, error) {
	if entry == "" || strings.TrimSpace(entry) != entry || strings.Contains(entry, "%") {
		return netip.Prefix{}, errors.New("must be an IP address or CIDR without whitespace or zone")
	}
	if !strings.Contains(entry, "/") {
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return netip.Prefix{}, errors.New("must be an IP address or CIDR")
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(entry)
	if err != nil {
		return netip.Prefix{}, errors.New("must be an IP address or CIDR")
	}
	if prefix.Addr().Is4In6() {
		if prefix.Bits() < 96 {
			return netip.Prefix{}, errors.New("an IPv4-mapped CIDR needs a prefix length of at least 96")
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), nil
}

func (a Admin) TrustedPrefixes() ([]netip.Prefix, error) {
	entries := defaultTrustedProxies
	if a.TrustedProxies != nil {
		entries = *a.TrustedProxies
	}
	out := make([]netip.Prefix, 0, len(entries))
	for i, entry := range entries {
		prefix, err := parseProxyEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("admin.trusted_proxies[%d]: %w", i, err)
		}
		out = append(out, prefix)
	}
	return out, nil
}

func resolveNode(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func checkAdminProxies(raw []byte) error {
	var top struct {
		Admin yaml.Node `yaml:"admin"`
	}
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return decodeFailure("decode admin", err)
	}
	if top.Admin.Kind == 0 {
		return nil
	}
	var admin struct {
		TrustedProxies yaml.Node `yaml:"trusted_proxies"`
	}
	if err := top.Admin.Decode(&admin); err != nil {
		return decodeFailure("decode admin", err)
	}
	field := &admin.TrustedProxies
	if field.Kind == 0 {
		return nil
	}
	list := resolveNode(field)
	if list.Kind != yaml.SequenceNode {
		return invalidf(reasonTrustedProxy, field.Line, "admin.trusted_proxies (line %d) must be a list; write [] to trust no proxy or delete the line for the default list", field.Line)
	}
	for i, item := range list.Content {
		item = resolveNode(item)
		if item.Kind != yaml.ScalarNode || item.ShortTag() == "!!null" {
			return invalidf(reasonTrustedProxy, item.Line, "admin.trusted_proxies[%d] (line %d) must be an IP address or CIDR", i, item.Line)
		}
		if _, err := parseProxyEntry(item.Value); err != nil {
			return invalidf(reasonTrustedProxy, item.Line, "admin.trusted_proxies[%d] (line %d): %w", i, item.Line, err)
		}
	}
	return nil
}
