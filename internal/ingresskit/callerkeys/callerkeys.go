package callerkeys

import (
	"net/http"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	headerAuthorization = "Authorization"
	headerAPIKey        = "x-api-key"
	headerGoogAPIKey    = "x-goog-api-key" //nolint:gosec
	queryKey            = "key"
)

const directValue = "true"

type Result struct {
	Keys []contract.Credential

	UpstreamKey contract.Credential
}

func Parse(r *http.Request) (Result, error) {
	direct, err := directFlag(r.Header)
	if err != nil {
		return Result{}, err
	}
	if direct {
		return parseDirect(r.Header)
	}
	return Result{Keys: credentials(
		r.Header.Get(contract.HeaderKey),
		authorizationKey(r.Header),
		r.Header.Get(headerAPIKey),
		r.Header.Get(headerGoogAPIKey),
		r.URL.Query().Get(queryKey),
	)}, nil
}

func parseDirect(h http.Header) (Result, error) {
	godwit := strings.TrimSpace(h.Get(contract.HeaderKey))
	for _, v := range []string{upstreamBearer(h), h.Get(headerAPIKey), h.Get(headerGoogAPIKey)} {

		if v = strings.TrimSpace(v); v == "" || v == godwit {
			continue
		}
		return Result{
			Keys:        credentials(godwit),
			UpstreamKey: contract.NewCredential([]byte(v)),
		}, nil
	}
	return Result{}, refuse(contract.HeaderDirectKey + " is true, but the request carries no upstream key in Authorization (as a Bearer token), " +
		headerAPIKey + " or " + headerGoogAPIKey + " that is not the " + contract.HeaderKey + " value")
}

func directFlag(h http.Header) (bool, error) {
	vs := h.Values(contract.HeaderDirectKey)
	switch len(vs) {
	case 0:
		return false, nil
	case 1:
		if strings.TrimSpace(vs[0]) == directValue {
			return true, nil
		}
		return false, refuse(contract.HeaderDirectKey + ` must be exactly "` + directValue + `" (lower case), or left out`)
	}
	return false, refuse(contract.HeaderDirectKey + " is given more than once")
}

func bearerToken(a string) (string, bool) {
	if len(a) >= 7 && strings.EqualFold(a[:7], "Bearer ") {
		return a[7:], true
	}
	return "", false
}

func authorizationKey(h http.Header) string {
	a := strings.TrimSpace(h.Get(headerAuthorization))
	if tok, ok := bearerToken(a); ok {
		return tok
	}
	if strings.EqualFold(a, "Bearer") {
		return ""
	}
	return a
}

func upstreamBearer(h http.Header) string {
	tok, _ := bearerToken(strings.TrimSpace(h.Get(headerAuthorization)))
	return tok
}

func credentials(candidates ...string) []contract.Credential {
	var (
		seen []string
		out  []contract.Credential
	)
	for _, v := range candidates {
		v = strings.TrimSpace(v)
		if v == "" || slices.Contains(seen, v) {
			continue
		}
		seen = append(seen, v)
		out = append(out, contract.NewCredential([]byte(v)))
	}
	return out
}

func refuse(msg string) error {
	return &contract.Reject{Status: http.StatusBadRequest, Message: msg}
}
