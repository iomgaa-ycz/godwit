package glmcoding

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func convertKimiCode(body []byte, observed time.Time) (contract.QuotaSignal, error) {
	var r struct {
		Usage  map[string]any `json:"usage"`
		Limits []struct {
			Window map[string]any `json:"window"`
			Detail map[string]any `json:"detail"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return contract.QuotaSignal{}, errors.New("kimi usage response is not the expected JSON")
	}
	var windows []contract.QuotaWindow
	for _, l := range r.Limits {
		d := l.Detail
		if d == nil {
			d = l.Window
		}
		span, err := kimiSpan(l.Window)
		if err != nil {
			return contract.QuotaSignal{}, err
		}
		w, ok, err := kimiWindow(d, kimiWindowName(span), span)
		if err != nil {
			return contract.QuotaSignal{}, err
		}
		if ok {
			windows = append(windows, w)
		}
	}
	w, ok, err := kimiWindow(r.Usage, "7 days", 7*24*time.Hour)
	if err != nil {
		return contract.QuotaSignal{}, err
	}
	if ok {
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return contract.QuotaSignal{}, errors.New("kimi usage response has no quota window")
	}
	sig := contract.QuotaSignal{Windows: kimiUniqueNames(windows), ObservedAt: observed, Complete: true}
	if err := contract.ValidateQuota(sig); err != nil {
		return contract.QuotaSignal{}, errors.New("kimi usage response has an invalid quota window")
	}
	return sig, nil
}

func kimiSpan(window map[string]any) (time.Duration, error) {
	if window == nil {
		return 0, nil
	}
	n := 0.0
	if v, ok := window["duration"]; ok && v != nil {
		f, err := kimiNumber(v)
		if err != nil {
			return 0, err
		}
		n = f
	}
	var unit string
	if v, ok := window["timeUnit"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			return 0, errors.New("kimi usage response has a window time unit of the wrong type")
		}
		unit = s
	}
	var span float64
	switch {
	case strings.Contains(unit, "MINUTE"):
		span = n * float64(time.Minute)
	case strings.Contains(unit, "HOUR"):
		span = n * float64(time.Hour)
	case strings.Contains(unit, "DAY"):
		span = n * float64(24*time.Hour)
	default:
		return 0, nil
	}
	if math.IsNaN(span) || math.IsInf(span, 0) || span < 0 || span > math.MaxInt64 {
		return 0, errors.New("kimi usage response has a window span out of range")
	}
	return time.Duration(span), nil
}

func kimiWindowName(span time.Duration) string {
	switch {
	case span > 0 && span%(24*time.Hour) == 0:
		return fmt.Sprintf("%d days", span/(24*time.Hour))
	case span >= time.Hour && span%time.Hour == 0:
		return fmt.Sprintf("%d hours", span/time.Hour)
	case span > 0:
		return fmt.Sprintf("%d minutes", span/time.Minute)
	}
	return "Allowance"
}

func kimiWindow(d map[string]any, name string, span time.Duration) (contract.QuotaWindow, bool, error) {
	if d == nil {
		return contract.QuotaWindow{}, false, nil
	}
	limit, present, err := kimiNumberField(d, "limit")
	if err != nil {
		return contract.QuotaWindow{}, false, err
	}
	if !present || limit <= 0 {
		return contract.QuotaWindow{}, false, nil
	}
	used, present, err := kimiNumberField(d, "used")
	if err != nil {
		return contract.QuotaWindow{}, false, err
	}
	if !present {
		left, leftPresent, err := kimiNumberField(d, "remaining")
		if err != nil {
			return contract.QuotaWindow{}, false, err
		}
		if !leftPresent {
			return contract.QuotaWindow{}, false, nil
		}
		used = limit - left
	}
	percent := used / limit * 100
	if math.IsNaN(percent) || math.IsInf(percent, 0) {
		return contract.QuotaWindow{}, false, errors.New("kimi usage response has a used percentage out of range")
	}
	return contract.QuotaWindow{
		Name:   name,
		Span:   span,
		Used:   max(0, min(100, percent)),
		Resets: kimiResets(d),
	}, true, nil
}

func kimiNumberField(d map[string]any, key string) (float64, bool, error) {
	v, ok := d[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	f, err := kimiNumber(v)
	if err != nil {
		return 0, false, err
	}
	return f, true, nil
}

func kimiNumber(v any) (float64, error) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, errors.New("kimi usage response has a number that is not one")
		}
		f = parsed
	default:
		return 0, errors.New("kimi usage response has a number that is not one")
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errors.New("kimi usage response has a number out of range")
	}
	return f, nil
}

func kimiResets(d map[string]any) time.Time {
	for _, key := range []string{"resetTime", "resetAt", "reset_at", "reset_time"} {
		s, ok := d[key].(string)
		if !ok || s == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			continue
		}
		if y := t.UTC().Year(); y < 0 || y > 9999 {
			continue
		}
		return t
	}
	return time.Time{}
}

func kimiUniqueNames(windows []contract.QuotaWindow) []contract.QuotaWindow {
	used := make(map[string]bool, len(windows))
	for i := range windows {
		name := windows[i].Name
		if !used[name] {
			used[name] = true
			continue
		}
		for n := 2; ; n++ {
			candidate := fmt.Sprintf("%s (%d)", name, n)
			if !used[candidate] {
				windows[i].Name = candidate
				used[candidate] = true
				break
			}
		}
	}
	return windows
}
