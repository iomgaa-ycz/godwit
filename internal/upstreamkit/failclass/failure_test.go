package failclass

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func near(got, want time.Duration) bool {
	d := got - want
	return d > -5*time.Second && d < 5*time.Second
}

func TestFailureReasons(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"code":null,"message":"ORF: Rate limit exceeded: free-models-per-min","param":null,"type":"rate_limit_error"}}`:                                    failRate,
		`{"error":{"message":"Rate limit reached for gpt-4o in organization org-x on tokens per min (TPM): Limit 30000, Used 29000"}}`:                                failRate,
		`{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization's rate limit of 50,000 input tokens per minute"}}`: failRate,
		`{"error":{"message":"Too Many Requests"}}`: failRate,
		`{"error":{"message":"Rate limit exceeded: free-models-per-day. Add 10 credits to unlock 1000 free model requests per day"}}`: failQuota,
		`{"type":"error","error":{"type":"rate_limit_error","message":"Claude AI usage limit reached|1790000000"}}`:                   failQuota,
		`{"error":{"type":"usage_limit_reached","message":"You've hit your usage limit."}}`:                                           failQuota,
		`{"error":{"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`:                       failQuota,
		`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`:                                         failCredit,
		`{"error":{"code":"1113","message":"余额不足或无可用资源包,请充值。"}}`:                                                                      failCredit,
		`{"error":{"message":"Zhipu GLM: 余额不足或无可用资源包,请充值。","type":"rate_limit_error"}}`:                                               failCredit,
		`{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}`:                         failCredit,
	} {
		if got := failure(429, []byte(body)); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
		}
	}
	if got := failure(403, []byte(`{"error":{"message":"rate limit exceeded for plan"}}`)); got != failQuota {
		t.Errorf("403: %s, want %s", got, failQuota)
	}
}

func TestClassify(t *testing.T) {
	const model = "glm-x"
	type want struct {
		category contract.Category
		pushback bool
		scope    contract.CooldownScope
		status   int
	}
	cases := []struct {
		name   string
		status int
		body   string
		want   want
	}{
		{"credit 402", 402, `{"error":{"message":"Insufficient balance"}}`, want{contract.SourceDead, false, "", 0}},
		{"quota 4xx", 400, `{"error":{"message":"今日额度已用完"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"rate 429", 429, `{"error":{"message":"Too Many Requests"}}`, want{contract.Transient, true, "", 0}},
		{"model unserved 404 words", 404, `{"error":{"message":"The model 'gpt-9' does not exist","type":"invalid_request_error","code":"model_not_found"}}`, want{contract.SourceDead, false, contract.CooldownModel, 0}},
		{"model retired 410", 410, `{"type":"error","error":{"type":"ModelDeprecated","message":"Model exo-free has been deprecated."}}`, want{contract.SourceDead, false, contract.CooldownModel, 0}},
		{"plain 404", 404, `{"error":{"message":"Not Found"}}`, want{contract.SourceDead, false, contract.CooldownModel, 0}},
		{"408", 408, `{"error":{"message":"timeout"}}`, want{contract.Transient, false, "", 0}},
		{"500", 500, `{"error":{"message":"internal"}}`, want{contract.Transient, false, "", 0}},
		{"529", 529, `{"error":{"message":"overloaded"}}`, want{contract.Transient, false, "", 0}},
		{"401", 401, `{"error":{"message":"invalid api key"}}`, want{contract.SourceDead, false, "", 0}},
		{"403 plain", 403, `{"error":{"message":"forbidden"}}`, want{contract.SourceDead, false, "", 0}},
		{"400 plain", 400, `{"error":{"message":"messages: field required"}}`, want{contract.RequestRejected, false, "", 0}},
		{"422", 422, `{"error":{"message":"bad shape"}}`, want{contract.RequestRejected, false, "", 0}},
		{"context too long", 400, `{"error":{"message":"This model's maximum context length is 8192 tokens","code":"context_length_exceeded"}}`, want{contract.RequestRejected, false, "", 0}},

		{"1113 429", 429, `{"error":{"code":"1113","message":"余额不足或无可用资源包,请充值。"}}`, want{contract.SourceDead, false, "", 0}},
		{"1113 429 escaped", 429, "{\"error\":{\"code\":\"1113\",\"message\":\"\\u4f59\\u989d\\u4e0d\\u8db3\\u6216\\u65e0\\u53ef\\u7528\\u8d44\\u6e90\\u5305,\\u8bf7\\u5145\\u503c\\u3002\"}}", want{contract.SourceDead, false, "", 0}},
		{"402 bare", 402, `{}`, want{contract.SourceDead, false, "", 0}},
		{"402 weekly limit", 402, `{"error":{"message":"Factory: You've reached your weekly standard usage limit (resets in 0h 19min). Switch to Droid Core or enable Extra Usage to continue."}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"429 rate limit reached", 429, `{"error":{"message":"Rate limit reached"}}`, want{contract.Transient, true, "", 0}},
		{"429 insufficient_quota", 429, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`, want{contract.SourceDead, false, "", 0}},
		{"500 load limit", 500, `当前模型 gpt-5.5 负载已经达到上限，请稍后重试 (request id: 20261011161901234567890abcdefgh)`, want{contract.Transient, false, "", 0}},
		{"403 token plan", 403, `{"error": {"code": 7,"message": "model is not available in the current token plan"}}`, want{contract.SourceDead, false, contract.CooldownModel, 0}},
		{"400 model does not exist", 400, "{\"error\":{\"message\":\"The model `x` does not exist\"}}", want{contract.SourceDead, false, contract.CooldownModel, 0}},

		{"400 max tokens limit", 400, `{"error":{"message":"max_tokens 超过上限"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 model input limit", 400, `{"error":{"message":"输入长度超过模型上限"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 image limit", 400, `{"error":{"message":"image count exceeded limit"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 tools limit", 400, `{"error":{"message":"tools limit reached"}}`, want{contract.RequestRejected, false, "", 0}},
		{"413 request size limit", 413, `{"error":{"message":"request size exceeded the limit"}}`, want{contract.RequestRejected, false, "", 0}},
		{"422 max tokens limit", 422, `{"error":{"message":"max_tokens exceeded limit"}}`, want{contract.RequestRejected, false, "", 0}},
		{"409 edit limit", 409, `{"error":{"message":"concurrent edit limit reached"}}`, want{contract.RequestRejected, false, "", 0}},
		{"415 media limit", 415, `{"error":{"message":"media count exceeded limit"}}`, want{contract.RequestRejected, false, "", 0}},

		{"400 input limit please wait", 400, `{"error":{"message":"Input tokens exceeded the limit, please wait"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 current quota", 400, `{"error":{"message":"You exceeded your current quota"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"400 api usage limits", 400, `{"error":{"message":"You have reached your API usage limits"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"422 plan quota", 422, `{"error":{"message":"套餐用量已用完"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"400 spend limit stays rejected", 400, `{"error":{"message":"You have reached your spend limit"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 key limit stays rejected", 400, `{"error":{"message":"key limit exceeded"}}`, want{contract.RequestRejected, false, "", 0}},
		{"400 credit balance", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, want{contract.SourceDead, false, "", 0}},
		{"403 call quota", 403, `{"error":{"message":"调用次数已达上限"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"429 daily quota", 429, `{"error":{"message":"daily quota exhausted"}}`, want{contract.SourceDead, false, contract.CooldownAccount, 0}},
		{"400 context 128000", 400, `{"error":{"code":"context_length_exceeded","message":"This model's maximum context length is 128000 tokens"}}`, want{contract.RequestRejected, false, "", 0}},
	}
	now := time.Now()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := Classify(tc.status, http.Header{}, []byte(tc.body), model, now)
			if err := f.Validate(); err != nil {
				t.Fatalf("failure %+v does not validate: %v", f, err)
			}
			wantStatus := tc.status
			if tc.want.status != 0 {
				wantStatus = tc.want.status
			}
			if f.Category != tc.want.category || f.Pushback != tc.want.pushback || f.Status != wantStatus {
				t.Errorf("got %s pushback %v status %d, want %s pushback %v status %d", f.Category, f.Pushback, f.Status, tc.want.category, tc.want.pushback, wantStatus)
			}
			switch {
			case tc.want.scope == "" && f.Cooldown != nil:
				t.Errorf("cooldown %+v, want none", f.Cooldown)
			case tc.want.scope != "" && (f.Cooldown == nil || f.Cooldown.Scope != tc.want.scope):
				t.Errorf("cooldown %+v, want scope %s", f.Cooldown, tc.want.scope)
			case tc.want.scope == contract.CooldownAccount && f.Cooldown.Reason != "quota":
				t.Errorf("account cooldown reason %q, want quota", f.Cooldown.Reason)
			case tc.want.scope == contract.CooldownModel && (f.Cooldown.Model != model || !near(f.Cooldown.Until.Sub(now), 12*time.Hour)):
				t.Errorf("model cooldown %+v, want %s for 12h", f.Cooldown, model)
			}
		})
	}
}

func TestQuotaCooldown(t *testing.T) {
	now := time.Now()
	at := now.Add(3 * time.Hour).In(time.FixedZone("", 8*3600))
	written := fmt.Sprintf(`{"error":{"message":"your usage will reset at %s UTC+8, please wait"}}`, at.Format("2006-01-02 15:04:05"))
	writtenZh := fmt.Sprintf(`{"error":{"message":"您的用量将在 %s UTC+8重置"}}`, at.Format("2006-01-02 15:04:05"))
	cases := []struct {
		name   string
		status int
		h      http.Header
		body   string
		want   time.Duration
	}{
		{"written reset", 429, nil, written, 3 * time.Hour},
		{"written reset, Chinese", 429, nil, writtenZh, 3 * time.Hour},
		{"claude code reset", 429, nil, fmt.Sprintf(`{"error":{"message":"Claude AI usage limit reached|%d"}}`, now.Add(2*time.Hour).Unix()), 2 * time.Hour},
		{"resets in", 402, nil, `{"error":{"message":"You've reached your weekly standard usage limit (resets in 1h 30min)."}}`, 90 * time.Minute},
		{"resets_in_seconds", 429, nil, `{"error":{"type":"usage_limit_reached","message":"You've hit your usage limit.","resets_in_seconds":600}}`, 10 * time.Minute},
		{"Retry-After", 429, http.Header{"Retry-After": {"120"}}, `{"error":{"message":"daily quota exhausted"}}`, 2 * time.Minute},
		{"x-ratelimit-reset", 429, http.Header{"X-Ratelimit-Reset-Requests": {"90s"}}, `{"error":{"message":"daily quota exhausted"}}`, 90 * time.Second},
		{"header held to an hour", 429, http.Header{"Retry-After": {"7200"}}, `{"error":{"message":"daily quota exhausted"}}`, time.Hour},
		{"nothing said", 429, nil, `{"error":{"message":"daily quota exhausted"}}`, 15 * time.Minute},
		{"5xx quota code", 503, nil, `{"error":{"code":"usage_limit_reached","message":"x"}}`, 15 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := Classify(tc.status, tc.h, []byte(tc.body), "m", now)
			if err := f.Validate(); err != nil {
				t.Fatal(err)
			}
			if f.Category != contract.SourceDead || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownAccount {
				t.Fatalf("failure %+v, want an account cooldown", f)
			}
			if got := f.Cooldown.Until.Sub(now); !near(got, tc.want) {
				t.Errorf("cooldown %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		h    http.Header
		want time.Duration
	}{
		{"seconds", http.Header{"Retry-After": {"7"}}, 7 * time.Second},
		{"fraction", http.Header{"Retry-After": {"1.5"}}, 1500 * time.Millisecond},
		{"over an hour", http.Header{"Retry-After": {"7200"}}, 2 * time.Hour},
		{"HTTP date", http.Header{"Retry-After": {now.Add(30 * time.Second).UTC().Format(http.TimeFormat)}}, 30 * time.Second},
		{"reset duration", http.Header{"X-Ratelimit-Reset-Tokens": {"1m30s"}}, 90 * time.Second},
		{"reset RFC 3339", http.Header{"Anthropic-Ratelimit-Requests-Reset": {now.Add(45 * time.Second).UTC().Format(time.RFC3339)}}, 45 * time.Second},
		{"reset unix", http.Header{"X-Ratelimit-Reset": {strconv.FormatInt(now.Add(60*time.Second).Unix(), 10)}}, 60 * time.Second},
		{"zero", http.Header{"Retry-After": {"0"}}, 0},
		{"past date", http.Header{"Retry-After": {now.Add(-time.Minute).UTC().Format(http.TimeFormat)}}, 0},
		{"none", http.Header{}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := retryAfter(tc.h, now)
			if tc.want == 0 && got != 0 || !near(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
