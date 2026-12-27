package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

func windowName(span time.Duration) string {
	if span%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d days", span/(24*time.Hour))
	}
	if span%time.Hour == 0 {
		return fmt.Sprintf("%d hours", span/time.Hour)
	}
	return fmt.Sprintf("%d minutes", span/time.Minute)
}

func window(used float64, seconds, at, after int64, now time.Time) (contract.QuotaWindow, error) {
	if math.IsNaN(used) || math.IsInf(used, 0) || used < 0 || seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
		return contract.QuotaWindow{}, errors.New("invalid quota window")
	}
	w := contract.QuotaWindow{Used: used, Span: time.Duration(seconds) * time.Second}
	w.Name = windowName(w.Span)
	if at > 0 {
		w.Resets = time.Unix(at, 0)
	} else if after > 0 {
		if after > math.MaxInt64/int64(time.Second) {
			return w, errors.New("invalid quota reset")
		}
		w.Resets = now.Add(time.Duration(after) * time.Second)
	}
	return w, nil
}

func headerWindows(h http.Header, now time.Time) ([]contract.QuotaWindow, error) {
	var windows []contract.QuotaWindow
	for _, kind := range []string{"primary", "secondary"} {
		prefix := "x-codex-" + kind
		var vals [4]string
		for i, suffix := range []string{"-used-percent", "-window-minutes", "-reset-at", "-reset-after-seconds"} {
			vals[i] = strings.TrimSpace(h.Get(prefix + suffix))
		}
		if vals == [4]string{} {
			continue
		}
		invalid := func(reason string) error { return &quotaHeaderError{kind, reason} }
		if vals[0] == "" {
			return nil, invalid("missing used-percent")
		}
		used, err := strconv.ParseFloat(vals[0], 64)
		if err != nil || math.IsNaN(used) || math.IsInf(used, 0) || used < 0 || used == 0 && !zeroHeaderNumber(vals[0]) {
			return nil, invalid("invalid used-percent")
		}
		if used == 0 && absentOrZeroInteger(vals[1]) && vals[2] == "" && absentOrZeroInteger(vals[3]) {
			continue
		}
		minutes, err := strconv.ParseInt(vals[1], 10, 64)
		if err != nil || minutes <= 0 || minutes > math.MaxInt64/60 {
			return nil, invalid("invalid window-minutes")
		}
		var resets [2]int64
		for i, v := range vals[2:] {
			if v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					return nil, invalid("invalid reset")
				}
				resets[i] = n
			}
		}
		w, err := window(used, minutes*60, resets[0], resets[1], now)
		if err != nil {
			if minutes > math.MaxInt64/int64(time.Minute) {
				return nil, invalid("invalid window-minutes")
			}
			return nil, invalid("invalid reset")
		}
		windows = append(windows, w)
	}
	return windows, nil
}

func zeroHeaderNumber(s string) bool {
	exponent := "eE"
	if i := strings.IndexAny(s, "xX"); i >= 0 {
		s = s[i+1:]
		exponent = "pP"
	}
	if i := strings.IndexAny(s, exponent); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(s, "+-0._") == ""
}

func absentOrZeroInteger(s string) bool {
	if s == "" {
		return true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n == 0
}

func zeroJSONNumber(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(s, "-0.") == ""
}

func (a *adapter) headerQuota(ctx context.Context, h, safe http.Header, now time.Time) *contract.QuotaSignal {
	ws, err := headerWindows(h, now)
	if err != nil {
		a.invalidQuota.Add(1)
		attrs := []any{"count", a.invalidQuota.Load()}
		var detail *quotaHeaderError
		if errors.As(err, &detail) {
			attrs = append(attrs, "window", detail.window, "reason", detail.reason)
			for _, field := range []string{"used-percent", "window-minutes", "reset-at", "reset-after-seconds"} {
				attrs = append(attrs, field, quotaExcerpt(safe.Get("x-codex-"+detail.window+"-"+field)))
			}
		}
		slog.WarnContext(ctx, "invalid codex response quota; ignoring all windows", attrs...)
		return nil
	}
	if len(ws) == 0 {
		return nil
	}
	return &contract.QuotaSignal{Windows: ws, ObservedAt: now}
}

func (*adapter) QuotaInterval(acct contract.UpstreamAccount) time.Duration {
	s, ok := acct.Settings.(settings)
	if ok && strings.HasSuffix(s.BaseURL, "/codex") {
		return 5 * time.Minute
	}
	return 0
}

func (a *adapter) QueryQuota(ctx context.Context, acct contract.UpstreamAccount) (contract.QuotaSignal, error) {
	s, ok := acct.Settings.(settings)
	if !ok || !strings.HasSuffix(s.BaseURL, "/codex") {
		return contract.QuotaSignal{}, errors.New("codex quota query requires a /codex base URL")
	}
	tok, err := a.tokens.Get(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy)
	if err != nil {
		return contract.QuotaSignal{}, fmt.Errorf("codex quota tokens: %w", err)
	}
	keys := tokenKeys(tok)
	for n := 0; n < 2; n++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(s.BaseURL, "/codex")+"/wham/usage", nil)
		if err != nil {
			return contract.QuotaSignal{}, errors.New("create codex quota request failed")
		}
		sign(req, tok, "", false)
		req = httpsend.WithProxy(req, acct.Proxy)
		res, err := a.client.Do(req) //nolint:bodyclose
		if err != nil {
			return contract.QuotaSignal{}, errors.New("codex quota connection failed")
		}
		now := time.Now()
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
		httpsend.CloseBody(ID, res.Body)
		if res.StatusCode == 401 && n == 0 {
			tok, err = a.tokens.Recover(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy, tok.AccessToken)
			if err != nil {
				return contract.QuotaSignal{}, fmt.Errorf("codex quota refresh (status %d): %w", res.StatusCode, err)
			}
			keys = append(keys, tokenKeys(tok)...)
			continue
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 || readErr != nil || len(body) > 1<<20 {
			return contract.QuotaSignal{}, fmt.Errorf("codex quota response failed (status %d)", res.StatusCode)
		}
		q, err := quotaBody(body, now)
		if err != nil {
			var number *quotaNumberError
			if errors.As(err, &number) {
				value := httpsend.RedactAll(number.value, keys, httpsend.Proxies(req)...)
				err = fmt.Errorf("%s number=%s", number.Error(), quotaExcerpt(value))
			} else {
				err = httpsend.RedactErrAll(err, keys, httpsend.Proxies(req)...)
			}
			return contract.QuotaSignal{}, fmt.Errorf("codex quota response failed (status %d): %w", res.StatusCode, err)
		}
		return q, nil
	}
	return contract.QuotaSignal{}, errors.New("codex quota retry exhausted")
}

func quotaBody(body []byte, now time.Time) (contract.QuotaSignal, error) {
	sig, err := quotaWindowsBody(body, now)
	if err == nil && len(sig.Windows) == 0 {
		err = errors.New("codex quota response has no windows")
	}
	return sig, err
}

func quotaWindowsBody(body []byte, now time.Time) (contract.QuotaSignal, error) {
	var root struct {
		Rate map[string]json.RawMessage `json:"rate_limit"`
	}
	if json.Unmarshal(body, &root) != nil || strings.TrimSpace(string(body)) == "null" {
		return contract.QuotaSignal{}, errors.New("invalid codex quota JSON")
	}
	sig := contract.QuotaSignal{Complete: true, ObservedAt: now}
	for _, name := range []string{"primary_window", "secondary_window"} {
		raw := root.Rate[name]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var v map[string]json.RawMessage
		if json.Unmarshal(raw, &v) != nil || v == nil {
			return contract.QuotaSignal{}, quotaFieldError(name, "window", raw)
		}
		placeholder := zeroJSONNumber(v["used_percent"])
		for _, key := range []string{"limit_window_seconds", "reset_at", "reset_after_seconds"} {
			placeholder = placeholder && (len(v[key]) == 0 || zeroJSONNumber(v[key]))
		}
		if placeholder {
			continue
		}
		var used float64
		if len(v["used_percent"]) == 0 || string(v["used_percent"]) == "null" || json.Unmarshal(v["used_percent"], &used) != nil || math.IsNaN(used) || math.IsInf(used, 0) || used < 0 || used == 0 && !zeroJSONNumber(v["used_percent"]) {
			return contract.QuotaSignal{}, quotaFieldError(name, "used_percent", v["used_percent"])
		}
		var ns [3]int64
		for i, k := range []string{"limit_window_seconds", "reset_at", "reset_after_seconds"} {
			b := v[k]
			if len(b) == 0 && i > 0 {
				continue
			}
			if len(b) == 0 || string(b) == "null" || json.Unmarshal(b, &ns[i]) != nil {
				return contract.QuotaSignal{}, quotaFieldError(name, k, b)
			}
		}
		w, err := window(used, ns[0], ns[1], ns[2], now)
		if err != nil {
			field := "reset_after_seconds"
			if ns[0] <= 0 || ns[0] > math.MaxInt64/int64(time.Second) {
				field = "limit_window_seconds"
			}
			return contract.QuotaSignal{}, quotaFieldError(name, field, v[field])
		}
		sig.Windows = append(sig.Windows, w)
	}
	return sig, nil
}
