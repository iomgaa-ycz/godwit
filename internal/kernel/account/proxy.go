package account

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func CheckProxy(value string) error {
	if value == "" || value == "direct" {
		return nil
	}
	bad := errors.New("proxy is invalid")
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "?#") {
		return bad
	}
	u, err := url.Parse(value)
	if err != nil || u.Opaque != "" || (u.Path != "" && u.EscapedPath() != "/") {
		return bad
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return bad
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" || strings.TrimSpace(host) != host {
		return bad
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return bad
	}
	return nil
}
