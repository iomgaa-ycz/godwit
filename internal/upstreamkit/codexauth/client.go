package codexauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	ClientID   = "app_EMoamEEZ73f0CkXaXp7hrann"
	Originator = "codex_cli_rs"

	Version = "0.167.2"
	authURL = "https://auth.openai.com"
)

func UserAgent() string {
	return fmt.Sprintf("%s/%s (%s unknown; %s) unknown", Originator, Version, runtime.GOOS, runtime.GOARCH)
}

type Client struct {
	http        *http.Client
	deviceHTTP  *http.Client
	baseURL     string
	globalProxy func() string
	now         func() time.Time
	sleep       func(context.Context, time.Duration) error
}

func NewClient(options ...Option) *Client {
	h := httpsend.NewClient()
	h.Timeout = 45 * time.Second
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	device := httpsend.NewHTTP1SingleAttemptClient()
	device.Timeout, device.CheckRedirect = h.Timeout, h.CheckRedirect
	c := &Client{http: h, deviceHTTP: device, baseURL: authURL, now: time.Now, sleep: sleep}
	for _, option := range options {
		option(c)
	}
	return c
}

type Option func(*Client)

func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(baseURL, "/") }
}

func WithGlobalProxy(current func() string) Option {
	return func(c *Client) { c.globalProxy = current }
}

func (c *Client) deviceProxy(proxy string) string {
	if proxy == "" && c.globalProxy != nil {
		return c.globalProxy()
	}
	return proxy
}

func WithClock(now func() time.Time, wait func(context.Context, time.Duration) error) Option {
	return func(c *Client) { c.now, c.sleep = now, wait }
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for codex device poll: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func (c *Client) post(ctx context.Context, path, contentType, proxy string, body []byte) (int, []byte, error) {
	return c.sendPost(ctx, c.http, path, contentType, proxy, body)
}

func (c *Client) devicePost(ctx context.Context, path, contentType, proxy string, body []byte) (int, []byte, error) {
	return c.sendPost(ctx, c.deviceHTTP, path, contentType, proxy, body)
}

func (c *Client) sendPost(ctx context.Context, client *http.Client, path, contentType, proxy string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, errors.New("create codex authentication request failed")
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("originator", Originator)
	req.Header.Set("User-Agent", UserAgent())
	req = httpsend.WithProxy(req, proxy)
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("codex authentication connection failed")
	}

	b, readErr := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
	closeErr := res.Body.Close()
	if readErr != nil || closeErr != nil || len(b) >= httpsend.ErrorBodyMost {
		return res.StatusCode, nil, errors.New("read codex authentication response failed")
	}
	return res.StatusCode, b, nil
}

func (c *Client) refresh(ctx context.Context, old Record, proxy string, reason RefreshReason) (Record, error) {
	b, err := json.Marshal(map[string]string{"client_id": ClientID, "grant_type": "refresh_token", "refresh_token": string(old.RefreshToken.Reveal()), "refresh_reason": string(reason)})
	if err != nil {
		return Record{}, &RefreshError{Reason: reason}
	}
	status, b, err := c.post(ctx, "/oauth/token", "application/json", proxy, b)
	if permanent(status, b) {
		return Record{}, &RefreshError{Reason: reason, Permanent: true}
	}
	if err != nil || status < 200 || status >= 300 {
		return Record{}, &RefreshError{Reason: reason}
	}
	var tokens tokenJSON
	if json.Unmarshal(b, &tokens) != nil || tokens.AccessToken == "" {
		return Record{}, &RefreshError{Reason: reason}
	}
	old.AccessToken = secret(tokens.AccessToken)
	if tokens.RefreshToken != "" {
		old.RefreshToken = secret(tokens.RefreshToken)
	}
	if tokens.IDToken != "" {
		old.IDToken = secret(tokens.IDToken)
		if id, _ := identity(tokens.IDToken); id != "" {
			old.AccountID = id
		}
	}
	old.LastRefresh = c.now().UTC()
	return old, nil
}

func permanent(status int, b []byte) bool {
	if status == http.StatusUnauthorized {
		return true
	}
	var raw struct {
		Error json.RawMessage `json:"error"`
		Code  string          `json:"code"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return false
	}
	code := ""
	if json.Unmarshal(raw.Error, &code) != nil || code == "" {
		var nested struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(raw.Error, &nested) == nil {
			code = nested.Code
		}
	}
	if code == "" {
		code = raw.Code
	}
	switch strings.ToLower(code) {
	case "refresh_token_expired", "refresh_token_reused", "refresh_token_invalidated":
		return true
	case "invalid_grant":
		return status == http.StatusBadRequest
	}
	return false
}

type Device struct {
	VerificationURL string
	UserCode        string
	id              contract.Credential
	interval        time.Duration
	expiresAt       time.Time
	proxy           contract.Credential
}

var (
	ErrDenied        = errors.New("denied")
	ErrTokenExchange = errors.New("token_exchange_failed")
	ErrUpstream      = errors.New("upstream_failed")
	ErrExpired       = errors.New("codex device login timed out after 15 minutes")
)

func (c *Client) Start(ctx context.Context, proxy string) (Device, error) {
	end := c.now().Add(15 * time.Minute)
	body, err := json.Marshal(map[string]string{"client_id": ClientID})
	if err != nil {
		return Device{}, ErrUpstream
	}
	effective := c.deviceProxy(proxy)
	status, b, err := c.devicePost(ctx, "/api/accounts/deviceauth/usercode", "application/json", effective, body)
	if err != nil || status < 200 || status >= 300 {
		return Device{}, ErrUpstream
	}
	var device struct {
		ID       string          `json:"device_auth_id"`
		Code     string          `json:"user_code"`
		Alt      string          `json:"usercode"`
		Interval json.RawMessage `json:"interval"`
	}
	if json.Unmarshal(b, &device) != nil {
		return Device{}, ErrUpstream
	}
	if device.Code == "" {
		device.Code = device.Alt
	}
	if device.ID == "" || device.Code == "" {
		return Device{}, ErrUpstream
	}
	return Device{
		VerificationURL: c.baseURL + "/codex/device", UserCode: device.Code,
		id: secret(device.ID), interval: pollInterval(device.Interval), expiresAt: end, proxy: secret(effective),
	}, nil
}

func (c *Client) Complete(ctx context.Context, proxy string, device Device) (Record, string, error) {
	ctx, cancel := context.WithTimeout(ctx, max(0, device.expiresAt.Sub(c.now())))
	defer cancel()
	body, err := json.Marshal(map[string]string{"device_auth_id": string(device.id.Reveal()), "user_code": device.UserCode})
	if err != nil {
		return Record{}, "", ErrUpstream
	}
	materials := []contract.Credential{device.id, device.proxy}
	for {
		remaining := device.expiresAt.Sub(c.now())
		if remaining <= 0 {
			return Record{}, "", ErrExpired
		}
		if err := c.sleep(ctx, min(device.interval, remaining)); err != nil {
			if ctx.Err() != nil {
				return Record{}, "", fmt.Errorf("codex device wait: %w", ctx.Err())
			}
			return Record{}, "", ErrUpstream
		}
		if !c.now().Before(device.expiresAt) {
			return Record{}, "", ErrExpired
		}
		effective := c.deviceProxy(proxy)
		materials = append(materials, secret(effective))
		status, b, err := c.devicePost(ctx, "/api/accounts/deviceauth/token", "application/json", effective, body)
		if err != nil {
			return Record{}, "", ErrUpstream
		}
		if status == http.StatusForbidden || status == http.StatusNotFound {
			continue
		}
		if status < 200 || status >= 300 {
			return Record{}, "", ErrDenied
		}
		var code struct {
			Code     string `json:"authorization_code"`
			Verifier string `json:"code_verifier"`
		}
		if json.Unmarshal(b, &code) != nil || code.Code == "" || code.Verifier == "" {
			return Record{}, "", ErrTokenExchange
		}
		effective = c.deviceProxy(proxy)
		materials = append(materials, secret(effective))
		return c.exchange(ctx, effective, code.Code, code.Verifier, materials)
	}
}

func pollInterval(raw json.RawMessage) time.Duration {
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		if seconds, err := n.Int64(); err == nil && seconds > 0 {
			return time.Duration(min(seconds, 900)) * time.Second
		}
	}
	return 5 * time.Second
}

func (c *Client) exchange(ctx context.Context, proxy, code, verifier string, materials []contract.Credential) (Record, string, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {ClientID}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {authURL + "/deviceauth/callback"}}
	status, b, err := c.devicePost(ctx, "/oauth/token", "application/x-www-form-urlencoded", proxy, []byte(form.Encode()))
	if err != nil && status == 0 {
		return Record{}, "", ErrUpstream
	}
	if err != nil || status < 200 || status >= 300 {
		return Record{}, "", ErrTokenExchange
	}
	var tokens tokenJSON
	if json.Unmarshal(b, &tokens) != nil || tokens.IDToken == "" || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		return Record{}, "", ErrTokenExchange
	}
	id, plan := identity(tokens.IDToken)
	r := Record{AccessToken: secret(tokens.AccessToken), RefreshToken: secret(tokens.RefreshToken), IDToken: secret(tokens.IDToken), AccountID: id, LastRefresh: c.now().UTC()}

	materials = append(materials, r.IDToken, r.AccessToken, r.RefreshToken, secret(code), secret(verifier))
	return r, httpsend.RedactAll(plan, materials), nil
}
