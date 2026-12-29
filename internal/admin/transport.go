package admin

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

const (
	bootstrapPath    = routePrefix + "bootstrap"
	signInPath       = routePrefix + "sign-in"
	signOutPath      = routePrefix + "sign-out"
	capabilitiesPath = routePrefix + "capabilities"
	myPasswordPath   = routePrefix + "my/password"
	myTokensPath     = routePrefix + "my/tokens"
	usersPath        = routePrefix + "users"
	userResetPath    = routePrefix + "users/reset-password"
	userEnablePath   = routePrefix + "users/enable"
)

var sensitivePaths = []string{bootstrapPath, signInPath, signOutPath, myPasswordPath, myTokensPath, usersPath, userResetPath, userEnablePath}

func (h *Handler) trusted(ip netip.Addr) bool {
	for _, prefix := range h.proxies {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *Handler) secure(r *http.Request, ip netip.Addr) bool {
	if r.TLS != nil {
		return true
	}
	if !h.remote || !ip.IsValid() {
		return false
	}
	values, _ := headerValues(r.Header, "X-Forwarded-Proto")
	return len(values) == 1 && !strings.Contains(values[0], ",") && strings.EqualFold(values[0], "https") && h.trusted(ip)
}

func needsTransport(path string, r *http.Request, api bool) bool {
	if !api || slices.Contains(sensitivePaths, path) || hasBrowserHeaders(r.Header) {
		return true
	}
	_, cookie := sessionCookies(r)
	return cookie
}
