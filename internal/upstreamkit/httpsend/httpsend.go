package httpsend

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const (
	ErrorBodyMost = 1 << 20

	ReplyBodyMost = 32 << 20
)

const responseHeaderTimeout = 10 * time.Minute

const idleConnsPerHost = 512

func NewClient() *http.Client { return newClient(false) }

func NewHTTP1Client() *http.Client { return newClient(true) }

func NewHTTP1SingleAttemptClient() *http.Client {
	client := newClient(true)
	client.Transport.(*proxyTransports).base.DisableKeepAlives = true
	return client
}

func newClient(http1 bool) *http.Client {
	base, _ := http.DefaultTransport.(*http.Transport)
	if base == nil {
		base = &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
	} else {
		base = base.Clone()
	}
	base.ResponseHeaderTimeout = responseHeaderTimeout
	base.MaxIdleConnsPerHost = idleConnsPerHost
	if base.MaxIdleConns != 0 && base.MaxIdleConns < idleConnsPerHost {
		base.MaxIdleConns = idleConnsPerHost
	}
	if http1 {
		base.ForceAttemptHTTP2 = false
		base.Protocols = new(http.Protocols)
		base.Protocols.SetHTTP1(true)
		base.TLSNextProto = nil
		if base.TLSClientConfig != nil {
			base.TLSClientConfig = base.TLSClientConfig.Clone()
			base.TLSClientConfig.NextProtos = []string{"http/1.1"}
		}
	}
	return &http.Client{Transport: &proxyTransports{base: base, environment: http.ProxyFromEnvironment, cache: make(map[string]*http.Transport)}}
}

type agentName string

func (a *agentName) UnmarshalJSON(raw []byte) error {
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil || s == nil {
		return errors.New("user_agent must be a string")
	}
	for i := 0; i < len(*s); i++ {
		if b := (*s)[i]; (b < ' ' && b != '\t') || b == 0x7f {
			return errors.New("user_agent must not contain control characters")
		}
	}
	*a = agentName(*s)
	return nil
}

type Settings struct {
	BaseURL   string    `json:"base_url"`
	UserAgent agentName `json:"user_agent,omitempty"`
}

func UserAgent() string { return "godwit/" + buildinfo.Version }

func (s Settings) Agent() string {
	if s.UserAgent != "" {
		return string(s.UserAgent)
	}
	return UserAgent()
}

func ParseSettings(raw json.RawMessage) (Settings, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return Settings{}, errors.New("account settings are missing; base_url is required")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Settings
	if err := dec.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("decode account settings: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Settings{}, errors.New("account settings have data after their JSON value")
	}
	if s.BaseURL == "" {
		return Settings{}, errors.New("account settings: base_url is required")
	}
	u, err := url.Parse(s.BaseURL)
	if err != nil {
		return Settings{}, errors.New("account settings: base_url is not a URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Settings{}, errors.New("account settings: base_url must be an absolute http or https address")
	}

	if u.User != nil || strings.ContainsAny(s.BaseURL, "?#") {
		return Settings{}, errors.New("account settings: base_url must be the address only, with no user name, password, query or fragment")
	}
	return s, nil
}

func SettingsOf(v any) (Settings, error) {
	s, ok := v.(Settings)
	if !ok {
		return Settings{}, fmt.Errorf("account settings are a %T, not the %T that ParseAccount returns", v, Settings{})
	}
	return s, nil
}

func RewriteModel(body []byte, model string) ([]byte, error) {
	v := gjson.GetBytes(body, "model")
	if v.Type == gjson.String && v.Str == model {
		return body, nil
	}
	if v.Type != gjson.String || v.Index <= 0 {
		out, err := sjson.SetBytes(body, "model", model)
		if err != nil {
			return nil, fmt.Errorf("set the model: %w", err)
		}
		return out, nil
	}
	name, err := json.Marshal(model)
	if err != nil {
		return nil, fmt.Errorf("encode the model: %w", err)
	}
	out := make([]byte, 0, len(body)+len(name))
	out = append(out, body[:v.Index]...)
	out = append(out, name...)
	return append(out, body[v.Index+len(v.Raw):]...), nil
}

func CloseBody(plugin string, b io.Closer) {
	if err := b.Close(); err != nil {
		slog.Warn("close the upstream response body", "plugin", plugin, "err", err)
	}
}

func Redact(s string, key contract.Credential, proxies ...*url.URL) string {
	return RedactAll(s, []contract.Credential{key}, proxies...)
}

func RedactAll(s string, keys []contract.Credential, proxies ...*url.URL) string {
	return redact.Replace(s, redact.Forms(keys, proxies, true))
}

func RedactBytes(b []byte, key contract.Credential, proxies ...*url.URL) []byte {
	return redact.Bytes(b, redact.Forms([]contract.Credential{key}, proxies, true))
}

func RedactErr(err error, key contract.Credential, proxies ...*url.URL) error {
	return RedactErrAll(err, []contract.Credential{key}, proxies...)
}

func RedactErrAll(err error, keys []contract.Credential, proxies ...*url.URL) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	if safe := redact.Replace(s, redact.Forms(keys, proxies, false)); safe != s {
		return errors.New(safe)
	}
	return err
}

func RedactFailure(f *contract.Failure, key contract.Credential, proxies ...*url.URL) {
	RedactFailureAll(f, []contract.Credential{key}, proxies...)
}

func RedactFailureAll(f *contract.Failure, keys []contract.Credential, proxies ...*url.URL) {
	forms := redact.Forms(keys, proxies, true)
	f.Message = redact.Replace(f.Message, forms)
	f.Type = redact.Replace(f.Type, forms)
	f.Code = redact.Replace(f.Code, forms)
	f.Param = redact.Replace(f.Param, forms)
	f.Raw = redact.Bytes(f.Raw, forms)
	if len(f.Raw) > 0 && !json.Valid(f.Raw) {
		f.Raw = nil
	}
	f.Err = RedactErrAll(f.Err, keys, proxies...)
	if f.Header != nil {
		f.Header = ResponseHeaderAll(f.Header, keys, proxies...)
	}
}

func ResponseHeader(h http.Header, key contract.Credential, proxies ...*url.URL) http.Header {
	return ResponseHeaderAll(h, []contract.Credential{key}, proxies...)
}

func ResponseHeaderAll(h http.Header, keys []contract.Credential, proxies ...*url.URL) http.Header {
	out := contract.ResponseHeaders(h)
	forms := redact.Forms(keys, proxies, true)
	for _, vs := range out {
		for i, v := range vs {
			vs[i] = redact.Replace(v, forms)
		}
	}
	return out
}

func ErrorBody(b []byte) []byte {
	if len(b) >= ErrorBodyMost || len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if !json.Valid(b) {
		return nil
	}
	return b
}

func ErrorFrame(b []byte) []byte {
	b = ErrorBody(b)
	if e := gjson.GetBytes(b, "error"); !e.IsObject() || len(e.Map()) == 0 {
		return nil
	}
	return b
}
