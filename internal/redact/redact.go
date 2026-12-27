package redact

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const Masked = "[key redacted]"

func KeyForms(key contract.Credential) []string {
	k := string(key.Reveal())
	if k == "" {
		return nil
	}
	forms := []string{k}
	add := func(f string) {
		if !slices.Contains(forms, f) {
			forms = append(forms, f)
		}
	}
	add(url.QueryEscape(k))
	if j, err := json.Marshal(k); err == nil {
		add(string(j[1 : len(j)-1]))
	} else {
		slog.Error("redact: encode the key as a JSON string", "err", err)
	}
	slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return forms
}

func Forms(keys []contract.Credential, proxies []*url.URL, addresses bool) []string {
	var forms []string
	add := func(s string) {
		if s != "" && !slices.Contains(forms, s) {
			forms = append(forms, s)
		}
	}
	for _, key := range keys {
		for _, form := range KeyForms(key) {
			add(form)
		}
	}
	for _, proxy := range proxies {
		if proxy == nil {
			continue
		}
		if proxy.User != nil {
			password, _ := proxy.User.Password()
			for _, value := range []string{proxy.User.Username(), password} {
				if value == "" {
					continue
				}
				for _, form := range KeyForms(contract.NewCredential([]byte(value))) {
					add(form)
				}
				add(url.User(value).String())
				add(url.UserPassword("", value).String()[1:])
			}
		}
		if addresses {
			add(proxy.Host)
			add(proxy.Hostname())
		}
	}
	slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return forms
}

const (
	maskValue byte = iota + 1
	maskAddress
	maskURL
	maskCredential
)

func Replace(s string, forms []string) string { return replaceCovered(s, coverForms(s, forms)) }

func coverForms(s string, forms []string) []byte {
	var covered []byte
	for _, form := range forms {
		if form == "" {
			continue
		}
		markedUntil := 0
		for offset := 0; offset < len(s); {
			i := strings.Index(s[offset:], form)
			if i < 0 {
				break
			}
			start := offset + i
			end := start + len(form)
			if covered == nil {
				covered = make([]byte, len(s))
			}
			for j := max(start, markedUntil); j < end; j++ {
				covered[j] = maskCredential
			}
			markedUntil = end
			offset = start + 1
		}
	}
	return covered
}

func replaceCovered(s string, covered []byte) string {
	if covered == nil {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		if covered[i] == 0 {
			out.WriteByte(s[i])
			i++
			continue
		}
		var kind byte
		for i < len(s) && covered[i] != 0 {
			kind = max(kind, covered[i])
			i++
		}
		switch kind {
		case maskURL:
			out.WriteString("[redacted URL]")
		case maskAddress:
			out.WriteString("[redacted IP]")
		case maskValue:
			out.WriteString("[redacted]")
		default:
			out.WriteString(Masked)
		}
	}
	return out.String()
}

func Bytes(b []byte, forms []string) []byte {
	if !slices.ContainsFunc(forms, func(f string) bool { return bytes.Contains(b, []byte(f)) }) {
		return b
	}
	return []byte(Replace(string(b), forms))
}
