package failclass

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	quotaRest = 15 * time.Minute

	longestWait = time.Hour

	longestQuota = 8 * 24 * time.Hour

	unservedRest = 12 * time.Hour

	longestWritten = 7 * 24 * time.Hour
)

const (
	failCredit = "credit"
	failQuota  = "quota"
	failRate   = "rate"
	failOther  = "other"
)

var (
	creditWords = regexp.MustCompile(`(?i)insufficient.?(balance|credit|fund)|balance|credit|billing|payment|arrear|overdue|suspended|余额|欠费|充值|账户.*(不足|停)`)

	brokeWords = regexp.MustCompile(`(?i)insufficient.?(balance|credit|fund)|\bcredits? (are )?exhausted\b|余额不足|欠费|请充值`)

	usedUpWords = regexp.MustCompile(`(?i)quota|usage.?limit|out of budget|budget (exceeded|exhausted)|limit.?reached|hit your .*limit|limit.{0,24}resets|exceeded.*(plan|limit)|额度|用量|套餐|上限`)

	requestQuotaWords = regexp.MustCompile(`(?i)quota|usage.?limit|out of budget|budget (exceeded|exhausted)|hit your .*limit|limit.{0,24}resets|exceeded.*plan|额度|用量|套餐`)

	rateWords = regexp.MustCompile(`(?i)rate.?limit|too many requests|per.?(second|sec|minute|min)\b|\b[rt]pm\b|频率|太频繁`)

	plannedWords = regexp.MustCompile(`(?i)quota|usage.?limit|hit your .*limit|limit.{0,24}resets|per.?(day|week|month)|daily|weekly|monthly|额度|用量|套餐|限额已用完`)

	resetsWords = regexp.MustCompile(`(?i)limit reached\|(\d{10})\b`)

	resetsWhen = regexp.MustCompile(`(?i)(?:\bresets? at|将在|将于)\s*(\d{4})-(\d{1,2})-(\d{1,2})[ T](\d{1,2}):(\d{2}):(\d{2})\s*(?:UTC|GMT)([+-])(\d{1,2})(?::?(\d{2}))?(?:\s*(?:重置|[,.;，。；]))`)

	quotaCodes = regexp.MustCompile(`(?i)limit reached\|\d{10}\b|usage_limit_reached|RESOURCE_EXHAUSTED`)

	resetsInWords = regexp.MustCompile(`(?i)\bresets? in (?:(\d+)\s*d(?:ays?)?\b\s*)?(?:(\d+)\s*h(?:ours?|rs?)?\b\s*)?(?:(\d+)\s*m(?:in(?:utes?|s)?)?\b)?`)
)

var (
	quotaWords = regexp.MustCompile(`(?i)quota|insufficient|balance|credit|billing|out of budget|budget (exceeded|exhausted)|exceeded|rate.?limit|usage.?limit|limit.?reached|hit your .*limit|limit.{0,24}resets|too many requests|overloaded|余额|额度|欠费|限流|频率|套餐|用量|上限`)

	unservedWords = regexp.MustCompile(`(?i)model.{0,80}(not (supported|accessible|available|found|enabled|allowed)|unsupported|does ?n[o']t exist|unknown|invalid)|(no such|unknown|invalid|unsupported) model|model_not_found|模型.{0,12}(不存在|不支持|无权|未开通)`)

	retiredWords = regexp.MustCompile(`(?i)"ModelDeprecated"|model_deprecated|model.{0,80}(has been|was|is now|is) (deprecated|retired|discontinued|decommissioned|sunset)`)

	refusedWords = regexp.MustCompile(`(?i)unapproved channel|illegal api invocation`)

	zdrCoded = regexp.MustCompile(`\\?"(type|code)\\?"\s*:\s*\\?"cmd_zdr_no_providers\\?"`)
)

var tooLongRe = regexp.MustCompile(`(?i)context_length_exceeded|prompt is too long|input is too long|(exceeds?|exceeded|over|beyond)( the)?( model'?s?)?( maximum)? context|context (length|limit|window) (exceeded|is exceeded)|maximum context length|too many (input |prompt )?tokens|上下文(长度)?(超|过长)|超(过|出)(了)?(模型)?(的)?(最大)?上下文` +
	`|input token count.*exceeds the maximum|maximum prompt length is \d|reduce the length of the messages|maximum allowed input length|longer than the model'?s context length|available context size|greater than the context length|prompt token count of [\d,]+ exceeds the limit|context window exceeds limit|exceeded model token limit|configured context size|prompt too long|prompt exceeds max length|context_window_exceeded|exceeded (max |maximum )?context length|range of input length should be|token limit exceeded|input tokens? (count )?(exceeds?|exceeded) (the )?(max(imum)? )?limit`)

var paceWords = regexp.MustCompile(`(?i)rate.?limit|per (minute|hour|day)|\bTP[MD]\b|please wait|try again later|throttl`)

func wordsOf(body []byte) []byte {
	if !bytes.Contains(body, []byte(`\u`)) {
		return body
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return body
	}
	out := append([]byte(nil), body...)
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case string:
			out = append(append(out, '\n'), x...)
		case map[string]any:
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(v)
	return out
}

func requestErrorStatus(status int) bool {
	switch status {
	case 400, 409, 413, 415, 422:
		return true
	default:
		return false
	}
}

func failure(status int, body []byte) string {
	body = wordsOf(body)
	switch {
	case overflowed(status, body):

		return failOther
	case status == 402 && usedUpWords.Match(body) && !creditWords.Match(body) && !bytes.Contains(body, []byte("insufficient_quota")):

		return failQuota
	case status == 402, creditWords.Match(body) && (status != 429 || brokeWords.Match(body)) || bytes.Contains(body, []byte("insufficient_quota")):
		return failCredit
	case status == 429 && resetsWhen.Match(body):

		return failQuota
	case status == 429 && rateWords.Match(body) && !plannedWords.Match(body):
		return failRate
	case status >= 500 && quotaCodes.Match(body),
		requestErrorStatus(status) && requestQuotaWords.Match(body),
		status < 500 && !requestErrorStatus(status) && usedUpWords.Match(body),
		status == 429 && plannedWords.Match(body):
		return failQuota
	case status == 429:
		return failRate
	}
	return failOther
}

func overflowed(status int, body []byte) bool {
	return (status == 400 || status == 413 || status == 422) && tooLong(status, string(wordsOf(body)))
}

func tooLong(status int, msg string) bool {
	if status < 400 || status >= 500 || status == http.StatusTooManyRequests {
		return false
	}
	m := strings.ToLower(msg)
	if strings.Contains(m, "max_tokens") || strings.Contains(m, "max_output_tokens") || strings.Contains(m, "max_completion_tokens") {
		return false
	}
	if paceWords.MatchString(msg) {
		return false
	}
	return tooLongRe.MatchString(msg)
}

func modelRefused(status int, body []byte) bool {
	if modelRetired(status, body) {
		return true
	}
	switch status {
	case 400, 403, 404, 422:
	default:
		return false
	}

	body = wordsOf(body)
	return unservedWords.Match(body) && !quotaWords.Match(body) && !refusedWords.Match(body) && !zdrRefused(status, body)
}

func modelRetired(status int, body []byte) bool {
	switch status {
	case 400, 404, 410, 422:
	default:
		return false
	}

	body = wordsOf(body)
	return retiredWords.Match(body) && !quotaWords.Match(body)
}

func zdrRefused(status int, body []byte) bool {
	return (status == 400 || status == 422) && zdrCoded.Match(body)
}

func resetsIn(body []byte, now time.Time) time.Duration {
	var e struct {
		Error struct {
			At int64 `json:"resets_at"`
			In int64 `json:"resets_in_seconds"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return 0
	}
	if t := time.Unix(e.Error.At, 0); e.Error.At > 0 && t.After(now) {
		return t.Sub(now)
	}
	return time.Duration(max(e.Error.In, 0)) * time.Second
}

func resetsAt(body []byte, now time.Time) time.Duration {
	if m := resetsWords.FindSubmatch(body); m != nil {
		if n, err := strconv.ParseInt(string(m[1]), 10, 64); err == nil && time.Unix(n, 0).After(now) {
			return time.Unix(n, 0).Sub(now)
		}
	}
	if d := resetsIn(body, now); d > 0 {
		return d
	}
	if d := resetsWritten(body, now); d > 0 {
		return d
	}
	if d := resetsZhipu(body, now); d > 0 {
		return d
	}
	return resetsAfter(body)
}

var zhipuResets = regexp.MustCompile(`(?:\bYour limit will reset at|您的限额将在)\s*(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?([\s\S]*)`)

var zhipuZone = time.FixedZone("UTC+8", 8*3600)

func resetsZhipu(body []byte, now time.Time) time.Duration {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return resetsZhipuText(body, now)
	}
	var read func(any) time.Duration
	read = func(v any) time.Duration {
		switch v := v.(type) {
		case string:
			return resetsZhipuText([]byte(v), now)
		case map[string]any:
			for _, x := range v {
				if d := read(x); d > 0 {
					return d
				}
			}
		case []any:
			for _, x := range v {
				if d := read(x); d > 0 {
					return d
				}
			}
		}
		return 0
	}
	return read(v)
}

func resetsZhipuText(body []byte, now time.Time) time.Duration {
	m := zhipuResets.FindSubmatch(body)
	if m == nil {
		return 0
	}

	after := strings.TrimSpace(string(m[7]))
	after = strings.TrimSpace(strings.TrimPrefix(after, "重置"))
	if strings.Trim(after, ".。!！,，;；") != "" {
		return 0
	}
	n := make([]int, 6)
	for i, g := range m[1:7] {
		if len(g) > 0 {
			n[i], _ = strconv.Atoi(string(g))
		}
	}
	y, mo, d, h, mi, sec := n[0], n[1], n[2], n[3], n[4], n[5]
	t := time.Date(y, time.Month(mo), d, h, mi, sec, 0, zhipuZone)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d || t.Hour() != h || t.Minute() != mi || t.Second() != sec {
		return 0
	}
	if w := t.Sub(now); w > 0 && w <= longestWritten {
		return w
	}
	return 0
}

func resetsAfter(body []byte) time.Duration {
	return spanWritten(resetsInWords.FindSubmatch(wordsOf(body)))
}

func spanWritten(m [][]byte) time.Duration {
	if m == nil || len(m[1])+len(m[2])+len(m[3]) == 0 {
		return 0
	}
	var d time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		if n, err := strconv.Atoi(string(m[i+1])); err == nil {
			d += time.Duration(n) * unit
		}
	}
	if d > longestWritten {
		return 0
	}
	return d
}

func resetsWritten(body []byte, now time.Time) time.Duration {
	m := resetsWhen.FindSubmatch(wordsOf(body))
	if m == nil {
		return 0
	}
	n := make([]int, 8)
	for i, g := range [][]byte{m[1], m[2], m[3], m[4], m[5], m[6], m[8], m[9]} {
		if len(g) == 0 {
			continue
		}
		v, err := strconv.Atoi(string(g))
		if err != nil {
			return 0
		}
		n[i] = v
	}
	y, mo, d, h, mi, sec, oh, om := n[0], n[1], n[2], n[3], n[4], n[5], n[6], n[7]
	if oh > 14 || om > 59 {
		return 0
	}
	off := oh*3600 + om*60
	if string(m[7]) == "-" {
		off = -off
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, 0, time.FixedZone("", off))

	if t.Year() != y || int(t.Month()) != mo || t.Day() != d || t.Hour() != h || t.Minute() != mi || t.Second() != sec {
		return 0
	}
	if w := t.Sub(now); w > 0 && w <= longestWritten {
		return w
	}
	return 0
}

func retryAfter(h http.Header, now time.Time) time.Duration {
	var d time.Duration
	if v := h.Get("Retry-After"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			d = time.Duration(n * float64(time.Second))
		} else if t, err := http.ParseTime(v); err == nil {
			d = t.Sub(now)
		}
	}
	for k, vs := range h {
		k = strings.ToLower(k)
		if d > 0 || len(vs) == 0 || !strings.Contains(k, "reset") || !strings.Contains(k, "ratelimit") {
			continue
		}
		v := vs[0]
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			d = max(d, t.Sub(now))
		} else if w, err := time.ParseDuration(v); err == nil {
			d = max(d, w)
		} else if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 1e9 {
			d = max(d, time.Unix(n, 0).Sub(now))
		}
	}
	if d <= 0 {
		return 0
	}
	return d
}

func quotaWait(body []byte, h http.Header, now time.Time) time.Duration {
	var reset time.Duration
	if _, msg, ok := MiniMaxError(body); ok {

		reset = resetsIn(body, now)
		if reset <= 0 {
			reset = resetsAt([]byte(msg), now)
		}
	}
	if reset <= 0 {
		reset = resetsAt(body, now)
	}
	d := quotaRest
	if reset > 0 {
		d = reset
	} else if w := min(retryAfter(h, now), longestWait); w > 0 {
		d = w
	}
	return min(d, longestQuota)
}

func ModelUnservedCooldown(model string, now time.Time) *contract.Cooldown {
	return &contract.Cooldown{Scope: contract.CooldownModel, Model: model, Until: now.Add(unservedRest), Reason: "model_unserved"}
}

func Classify(status int, h http.Header, body []byte, model string, now time.Time) *contract.Failure {
	words := body
	if _, msg, ok := MiniMaxError(body); ok {
		if status >= 200 && status < 300 {
			status, _ = DataError(body, "")
		}

		words = append(append(bytes.Clone(wordsOf(body)), '\n'), msg...)
	}
	f := &contract.Failure{
		Status:     status,
		RetryAfter: retryAfter(h, now),
	}
	switch why := failure(status, words); {
	case why == failCredit:

		f.Category = contract.SourceDead
	case why == failQuota:
		f.Category = contract.SourceDead
		f.Cooldown = &contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(quotaWait(body, h, now)), Reason: "quota"}
	case why == failRate:
		f.Category, f.Pushback = contract.Transient, true
	case modelRefused(status, words), status == http.StatusNotFound:

		f.Category = contract.SourceDead
		f.Cooldown = ModelUnservedCooldown(model, now)
	case status == http.StatusRequestTimeout, status >= 500:
		f.Category = contract.Transient
	case status == http.StatusUnauthorized, status == http.StatusForbidden:

		f.Category = contract.SourceDead
	case status >= 400:
		f.Category = contract.RequestRejected
	default:

		f.Category = contract.Transient
	}
	return f
}
