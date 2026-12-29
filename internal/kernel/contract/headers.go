package contract

import (
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

func SensitiveHeader(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie",

		strings.ToLower(HeaderKey):
		return true
	}
	return strings.Contains(n, "api-key") ||
		strings.Contains(n, "authorization") ||
		strings.Contains(n, "secret") ||
		strings.Contains(n, "assertion") ||
		strings.Contains(n, "jwt") ||
		strings.HasPrefix(n, "cf-access-") ||
		strings.HasPrefix(n, "x-amzn-oidc-") ||
		strings.HasSuffix(n, "-token") ||
		strings.HasSuffix(n, "_token")
}

func EnvelopeHeader(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for _, k := range slices.Sorted(maps.Keys(h)) {
		if SensitiveHeader(k) {
			continue
		}
		c := http.CanonicalHeaderKey(k)
		out[c] = append(out[c], h[k]...)
	}
	return out
}

func PeerIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap()
}

var responseHeaderDrop = map[string]bool{
	"connection":         true,
	"proxy-connection":   true,
	"keep-alive":         true,
	"proxy-authenticate": true,
	"te":                 true,
	"trailer":            true,
	"transfer-encoding":  true,
	"upgrade":            true,

	"content-length":   true,
	"content-encoding": true,
	"content-type":     true,

	"set-cookie2":      true,
	"www-authenticate": true,

	"host":                             true,
	"date":                             true,
	"server":                           true,
	"alt-svc":                          true,
	"strict-transport-security":        true,
	"access-control-allow-origin":      true,
	"access-control-allow-methods":     true,
	"access-control-allow-headers":     true,
	"access-control-expose-headers":    true,
	"access-control-allow-credentials": true,
	"access-control-max-age":           true,
}

func ResponseHeaders(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for k, vs := range h {
		n := strings.ToLower(strings.TrimSpace(k))
		if responseHeaderDrop[n] || SensitiveHeader(n) {
			continue
		}
		out[k] = slices.Clone(vs)
	}
	return out
}
