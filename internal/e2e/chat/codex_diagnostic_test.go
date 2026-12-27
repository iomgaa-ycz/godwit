package chat_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type codexQuotaDiagnostic struct {
	mu         sync.Mutex
	models     atomic.Int32
	quotas     atomic.Int32
	blocked    atomic.Int32
	keys       []contract.Credential
	credential contract.Credential
	proxy      string
	replies    []codexQuotaObservation
}

type codexQuotaObservation struct {
	Route       string            `json:"route"`
	Status      int               `json:"status"`
	MediaType   string            `json:"media_type,omitempty"`
	Headers     map[string]string `json:"quota_headers,omitempty"`
	OtherNames  []string          `json:"other_codex_header_names,omitempty"`
	RateFields  []string          `json:"rate_limit_fields,omitempty"`
	WindowValue map[string]string `json:"window_fields,omitempty"`
}

func diagnosticText(s string, keys []contract.Credential, proxies ...*url.URL) string {
	s = httpsend.RedactAll(s, keys, proxies...)
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) > 64 {
		s = s[:64]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func diagnosticRequestHeaders(h http.Header) http.Header {
	headers := h.Clone()
	headers.Del("Accept-Encoding")
	return headers
}

func diagnosticQuotaError(err error, credential contract.Credential) string {
	if err == nil {
		return "no quota windows"
	}
	seed, parseErr := codexauth.ParseSeed(credential.Reveal())
	if parseErr != nil {
		return "quota error unavailable: invalid seed"
	}
	keys := []contract.Credential{credential, seed.AccessToken, seed.RefreshToken, seed.IDToken}
	keys = append(keys, codexauth.CachedTokens(credential.Reveal())...)
	return diagnosticText(err.Error(), keys)
}

func (d *codexQuotaDiagnostic) credentials(authorization string) ([]contract.Credential, error) {
	access := strings.TrimPrefix(authorization, "Bearer ")
	var current []contract.Credential
	if !d.credential.IsZero() {
		current = codexauth.CachedTokens(d.credential.Reveal())
		if len(current) != 3 || !bytes.Equal(current[0].Reveal(), []byte(access)) {
			return nil, errors.New("diagnostic current credentials unavailable")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keys = append(d.keys, current...)
	d.keys = append(d.keys, contract.NewCredential([]byte(access)))
	return slices.Clone(d.keys), nil
}

func diagnosticJSONValue(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return "missing"
	}
	switch s[0] {
	case '"':
		return "type:string"
	case '{':
		return "type:object"
	case '[':
		return "type:array"
	case 't', 'f':
		return "type:boolean"
	case 'n':
		return "type:null"
	default:
		return s
	}
}

func (d *codexQuotaDiagnostic) observe(route string, res *http.Response, body []byte, keys []contract.Credential, proxies ...*url.URL) {
	safe := func(s string) string { return diagnosticText(s, keys, proxies...) }
	o := codexQuotaObservation{Route: route, Status: res.StatusCode}
	if route == "model" {
		o.Headers = map[string]string{}
		allowed := map[string]bool{}
		for _, window := range []string{"primary", "secondary"} {
			for _, field := range []string{"used-percent", "window-minutes", "reset-at", "reset-after-seconds"} {
				name := "x-codex-" + window + "-" + field
				allowed[name] = true
				o.Headers[name] = safe(res.Header.Get(name))
			}
		}
		for k := range res.Header {
			name := strings.ToLower(k)
			if strings.HasPrefix(name, "x-codex-") && !allowed[name] {
				o.OtherNames = append(o.OtherNames, safe(name))
			}
		}
		sort.Strings(o.OtherNames)
	} else {
		media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if err != nil {
			media = "invalid"
		}
		o.MediaType = safe(media)
		var root struct {
			Rate map[string]json.RawMessage `json:"rate_limit"`
		}
		if json.Unmarshal(body, &root) == nil {
			for k := range root.Rate {
				o.RateFields = append(o.RateFields, safe(k))
			}
			sort.Strings(o.RateFields)
			o.WindowValue = map[string]string{}
			for _, window := range []string{"primary_window", "secondary_window"} {
				var fields map[string]json.RawMessage
				if json.Unmarshal(root.Rate[window], &fields) != nil || fields == nil {
					o.WindowValue[window] = safe(diagnosticJSONValue(root.Rate[window]))
					continue
				}
				for _, field := range []string{"used_percent", "limit_window_seconds", "reset_at", "reset_after_seconds"} {
					o.WindowValue[window+"."+field] = safe(diagnosticJSONValue(fields[field]))
				}
			}
		}
	}
	d.mu.Lock()
	d.replies = append(d.replies, o)
	d.mu.Unlock()
}

func (d *codexQuotaDiagnostic) report() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, err := json.Marshal(struct {
		Replies []codexQuotaObservation `json:"replies"`
		Models  int32                   `json:"model_network_attempts"`
		Quotas  int32                   `json:"quota_network_attempts"`
		Blocked int32                   `json:"blocked_attempts"`
	}{d.replies, d.models.Load(), d.quotas.Load(), d.blocked.Load()})
	if err != nil {
		return nil, fmt.Errorf("encode Codex quota diagnostic: %w", err)
	}
	return b, nil
}

func (d *codexQuotaDiagnostic) relay(base string) *httptest.Server {
	client := httpsend.NewHTTP1SingleAttemptClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var counter *atomic.Int32
		var maxAttempts int32
		route, endpoint, method := "", "", ""
		switch r.URL.Path {
		case "/codex/responses":
			counter, maxAttempts, route = &d.models, 1, "model"
			endpoint, method = base+"/codex/responses", http.MethodPost
		case "/wham/usage":
			counter, maxAttempts, route = &d.quotas, 2, "quota"
			endpoint, method = base+"/wham/usage", http.MethodGet
		default:
			http.Error(w, "unexpected diagnostic route", http.StatusBadRequest)
			return
		}
		keys, err := d.credentials(r.Header.Get("Authorization"))
		if err != nil {
			http.Error(w, "diagnostic credentials unavailable", http.StatusBadGateway)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), method, endpoint, r.Body)
		if err != nil {
			http.Error(w, "construct diagnostic request failed", http.StatusBadGateway)
			return
		}
		req.Header = diagnosticRequestHeaders(r.Header)
		req = httpsend.WithProxy(req, d.proxy)

		for {
			n := counter.Load()
			if n >= maxAttempts {
				d.blocked.Add(1)
				http.Error(w, "diagnostic request budget exhausted", http.StatusTooManyRequests)
				return
			}
			if counter.CompareAndSwap(n, n+1) {
				break
			}
		}
		res, err := client.Do(req) //nolint:bodyclose
		if err != nil {
			http.Error(w, "diagnostic connection failed", http.StatusBadGateway)
			return
		}
		defer httpsend.CloseBody("codex-diagnostic", res.Body)
		var body []byte
		var readErr error
		if route == "quota" {
			body, readErr = io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
		}

		d.observe(route, res, body, keys, httpsend.Proxies(req)...)
		for k, vs := range contract.ResponseHeaders(res.Header) {
			w.Header()[k] = slices.Clone(vs)
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		if route == "quota" {
			if _, err := w.Write(body); err != nil {
				return
			}
			if readErr != nil {
				w.(http.Flusher).Flush()

				panic(http.ErrAbortHandler)
			}
			return
		}
		buf := make([]byte, 16<<10)
		for {
			n, readErr := res.Body.Read(buf)
			if n > 0 {
				if _, err := w.Write(buf[:n]); err != nil {
					return
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			if readErr != nil {
				return
			}
		}
	}))
}
