package admin

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func headerValues(h http.Header, name string) (values []string, present bool) {
	for key, v := range h {
		if strings.EqualFold(key, name) {
			present = true
			values = append(values, v...)
		}
	}
	return values, present
}

func hasBrowserHeaders(h http.Header) bool {
	return present(h, "Origin", "Sec-Fetch-Site")
}

func canonicalOrigin(u *url.URL) (string, bool) {
	if u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return "", false
	}
	host := u.Hostname()
	if host == "" || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(host, "*\r\n\t ") {
		return "", false
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || port[0] == '0' {
			return "", false
		}
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" && (u.Scheme != "http" || port != "80") && (u.Scheme != "https" || port != "443") {
		host += ":" + port
	}
	return u.Scheme + "://" + strings.ToLower(host), true
}

func requestOrigin(r *http.Request, secure bool) (string, bool) {
	if hosts, _ := headerValues(r.Header, "Host"); len(hosts) > 1 || r.Host == "" || strings.ContainsAny(r.Host, "@/?#\\ \r\n\t%") {
		return "", false
	}
	scheme := "http"
	if secure {
		scheme = "https"
	}
	u, err := url.Parse(scheme + "://" + r.Host)
	if err != nil {
		return "", false
	}
	return canonicalOrigin(u)
}

func sameOrigin(r *http.Request, secure bool) bool {
	site, hasSite := headerValues(r.Header, "Sec-Fetch-Site")
	if hasSite && (len(site) != 1 || site[0] != "same-origin" && site[0] != "none") {
		return false
	}
	origins, hasOrigin := headerValues(r.Header, "Origin")
	if !hasOrigin {
		return true
	}
	if len(origins) != 1 || strings.Contains(origins[0], ",") {
		return false
	}
	if strings.ContainsAny(origins[0], "\r\n") {
		return false
	}
	value := strings.TrimSpace(origins[0])
	if value == "" || strings.ContainsAny(value, "#%") {
		return false
	}
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	got, ok := canonicalOrigin(u)
	if !ok {
		return false
	}
	want, ok := requestOrigin(r, secure)
	return ok && got == want
}
