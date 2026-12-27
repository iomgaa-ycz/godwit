package glmcoding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type Plan string

func (p *Plan) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || (s != "glm-coding" && s != "minimax-token" && s != "deepseek" && s != "kimi-code") {
		return errors.New("plan must be the string glm-coding, minimax-token, deepseek or kimi-code")
	}
	*p = Plan(s)
	return nil
}

func (p Plan) Interval() time.Duration {
	if p == "glm-coding" || p == "minimax-token" || p == "deepseek" || p == "kimi-code" {
		return time.Minute
	}
	return 0
}

type Settings struct {
	httpsend.Settings
	Plan Plan `json:"plan,omitempty"`
}

func ParseSettings(raw json.RawMessage) (Settings, error) {
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("decode account settings: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Settings{}, errors.New("account settings have data after their JSON value")
	}
	base, err := json.Marshal(s.Settings)
	if err != nil {
		return Settings{}, fmt.Errorf("encode base settings: %w", err)
	}
	if _, err := httpsend.ParseSettings(base); err != nil {
		return Settings{}, fmt.Errorf("base settings: %w", err)
	}
	return s, nil
}

func Check(plan Plan, base, path string) error {
	if plan == "" {
		return nil
	}
	if plan == "deepseek" {
		if path == "/api/anthropic" {
			return errors.New("deepseek plan requires the OpenAI-compatible adapter")
		}
		path = "/v1"
	}
	if plan == "minimax-token" {
		if path == "/api/anthropic" {
			path = "/anthropic"
		} else {
			path = "/v1"
		}
	}
	if plan == "kimi-code" {
		if path == "/api/anthropic" {
			return errors.New("kimi-code plan requires the OpenAI-compatible adapter")
		}
		path = "/coding/v1"
	}
	if _, err := planEndpoint(plan, base); err != nil {
		return err
	}
	u, _ := url.Parse(base)
	if strings.TrimRight(u.EscapedPath(), "/") != path {
		return fmt.Errorf("%s base_url must use path %s", plan, path)
	}
	return nil
}

func planEndpoint(plan Plan, base string) (string, error) {
	if plan == "glm-coding" {
		return endpoint(base)
	}
	if plan == "deepseek" {
		u, err := url.Parse(base)
		if err != nil || u.Scheme != "https" || u.Host != "api.deepseek.com" || u.User != nil || strings.ContainsAny(base, "?#") {
			return "", errors.New("deepseek base_url must use https and official host api.deepseek.com without a port")
		}
		return "https://api.deepseek.com/user/balance", nil
	}
	if plan == "kimi-code" {
		u, err := url.Parse(base)
		if err != nil || u.Scheme != "https" || (u.Host != "api.kimi.com" && u.Host != "api.kimi.ai") || u.User != nil || strings.ContainsAny(base, "?#") {
			return "", errors.New("kimi-code base_url must use https and official host api.kimi.com or api.kimi.ai without a port")
		}
		return strings.TrimRight(base, "/") + "/usages", nil
	}
	if plan != "minimax-token" {
		return "", errors.New("quota query requires a supported plan")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || (u.Host != "api.minimax.cn" && u.Host != "api.minimaxi.com" && u.Host != "api.minimax.io") || u.User != nil || strings.ContainsAny(base, "?#") {
		return "", errors.New("minimax-token base_url must use https and official host api.minimax.cn, api.minimaxi.com or api.minimax.io without a port")
	}
	return "https://" + u.Host + "/v1/token_plan/remains", nil
}

func endpoint(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || (u.Host != "open.bigmodel.cn" && u.Host != "api.z.ai") || u.User != nil || strings.ContainsAny(base, "?#") {
		return "", errors.New("glm-coding base_url must use https and official host open.bigmodel.cn or api.z.ai without a port")
	}
	return "https://" + u.Host + "/api/monitor/usage/quota/limit", nil
}

func Query(ctx context.Context, client *http.Client, plan Plan, base string, acct contract.UpstreamAccount) (sig contract.QuotaSignal, err error) {
	address, err := planEndpoint(plan, base)
	if err != nil {
		return sig, err
	}
	if acct.Credential.IsZero() {
		return sig, errors.New("quota query requires an account key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return sig, errors.New("construct quota query failed")
	}
	authorization := string(acct.Credential.Reveal())
	if plan == "minimax-token" || plan == "deepseek" || plan == "kimi-code" {
		authorization = "Bearer " + authorization
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Accept", "application/json")
	req = httpsend.WithProxy(req, acct.Proxy)
	defer func() {
		if plan == "deepseek" && err != nil {
			err = errors.New(httpsend.Redact(err.Error(), acct.Credential, httpsend.Proxies(req)...))
		} else {
			err = httpsend.RedactErr(err, acct.Credential, httpsend.Proxies(req)...)
		}
	}()

	queryClient := *client
	queryClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := queryClient.Do(req)
	if err != nil {
		return sig, fmt.Errorf("send quota query: %w", err)
	}
	observed := time.Now()
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			slog.Warn("close quota response body", "err", httpsend.RedactErr(closeErr, acct.Credential, httpsend.Proxies(req)...))
		}
	}()
	body, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
	if err != nil {
		return sig, fmt.Errorf("read quota response: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return sig, fmt.Errorf("quota query returned HTTP status %d", res.StatusCode)
	}
	if len(body) == httpsend.ErrorBodyMost {
		return sig, errors.New("quota response reached the 1 MiB read limit")
	}
	if plan == "deepseek" {
		return convertDeepSeek(body, observed)
	}
	if plan == "minimax-token" {
		return convertMiniMax(body, observed)
	}
	if plan == "kimi-code" {
		return convertKimiCode(body, observed)
	}
	return convert(body, observed)
}

func convert(body []byte, observed time.Time) (contract.QuotaSignal, error) {
	var r struct {
		Success *bool `json:"success"`
		Data    *struct {
			Limits *[]struct {
				Type          string   `json:"type"`
				Unit          int      `json:"unit"`
				Number        int64    `json:"number"`
				Percentage    *float64 `json:"percentage"`
				NextResetTime int64    `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	var sig contract.QuotaSignal
	if err := json.Unmarshal(body, &r); err != nil {
		return sig, fmt.Errorf("decode quota response: %w", err)
	}
	if (r.Success != nil && !*r.Success) || r.Data == nil || r.Data.Limits == nil {
		return sig, errors.New("quota response has no successful data.limits")
	}
	sig.ObservedAt, sig.Complete = observed, true
	for _, l := range *r.Data.Limits {
		if strings.EqualFold(l.Type, "TIME_LIMIT") || l.Percentage == nil {
			continue
		}
		w := contract.QuotaWindow{Used: *l.Percentage}
		if l.NextResetTime > 0 {
			w.Resets = time.UnixMilli(l.NextResetTime)
		}
		switch l.Unit {
		case 3:
			n := l.Number
			if n <= 0 {
				n = 5
			}

			if n > int64((1<<63-1)/time.Hour) {
				return contract.QuotaSignal{}, errors.New("quota window span is too large")
			}
			w.Name, w.Span = fmt.Sprintf("%d hours", n), time.Duration(n)*time.Hour
		case 6:
			w.Name, w.Span = "7 days", 7*24*time.Hour
		default:
			w.Name = fmt.Sprintf("unit %d number %d", l.Unit, l.Number)
		}
		sig.Windows = append(sig.Windows, w)
	}
	if len(sig.Windows) == 0 {
		return contract.QuotaSignal{}, errors.New("quota response has no model quota windows")
	}
	return sig, nil
}

func convertMiniMax(body []byte, observed time.Time) (contract.QuotaSignal, error) {
	var r struct {
		Base *struct {
			Code *int   `json:"status_code"`
			Msg  string `json:"status_msg"`
		} `json:"base_resp"`
		Remains *[]struct {
			Model      string   `json:"model_name"`
			Start      int64    `json:"start_time"`
			End        int64    `json:"end_time"`
			Left       *float64 `json:"current_interval_remaining_percent"`
			Status     int      `json:"current_interval_status"`
			WeekStart  int64    `json:"weekly_start_time"`
			WeekEnd    int64    `json:"weekly_end_time"`
			WeekLeft   *float64 `json:"current_weekly_remaining_percent"`
			WeekStatus int      `json:"current_weekly_status"`
		} `json:"model_remains"`
	}
	var sig contract.QuotaSignal
	if err := json.Unmarshal(body, &r); err != nil {
		return sig, fmt.Errorf("decode quota response: %w", err)
	}
	if r.Base == nil || r.Base.Code == nil {
		return sig, errors.New("quota response has no base_resp.status_code")
	}
	if *r.Base.Code != 0 {
		return sig, fmt.Errorf("quota response status %d: %s", *r.Base.Code, r.Base.Msg)
	}
	if r.Remains == nil {
		return sig, errors.New("quota response has no model_remains")
	}
	for _, k := range *r.Remains {
		if k.Model != "general" {
			continue
		}
		sig.ObservedAt, sig.Complete = observed, true
		for i, x := range []struct {
			left       *float64
			status     int
			start, end int64
		}{{k.Left, k.Status, k.Start, k.End}, {k.WeekLeft, k.WeekStatus, k.WeekStart, k.WeekEnd}} {
			if x.status == 3 {
				continue
			}
			if x.left == nil && x.status != 2 {
				return contract.QuotaSignal{}, errors.New("quota response has a general window without a remaining percentage")
			}
			w := contract.QuotaWindow{Name: "interval", Used: 100}
			if x.status != 2 {
				w.Used = max(0, min(100, 100-*x.left))
			}
			if x.start > 0 && x.end > 0 {
				w.Span = max(0, miniMaxTime(x.end).Sub(miniMaxTime(x.start)))
			}
			if x.end > 0 {
				w.Resets = miniMaxTime(x.end)
			}
			if i == 1 {
				w.Name = "7 days"
				if w.Span == 0 {
					w.Span = 7 * 24 * time.Hour
				}
			} else if w.Span >= time.Hour {
				w.Name = fmt.Sprintf("%d hours", w.Span/time.Hour)
			}
			sig.Windows = append(sig.Windows, w)
		}
		return sig, nil
	}
	return sig, errors.New("quota response has no general model quota")
}

func miniMaxTime(n int64) time.Time {
	if n < 1e12 {
		return time.Unix(n, 0)
	}
	return time.UnixMilli(n)
}
