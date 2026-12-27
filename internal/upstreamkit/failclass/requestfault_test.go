package failclass

import "testing"

const (
	grokShape422 = `{"error":"Failed to deserialize the JSON body into the target type: input[0]: unknown item type \"additional_tools\"; expected one of: message, reasoning, function_call"}`

	commandCodeBare400 = `{"message":"invalid request error trace_id: 251c3c29761c17fdc459480ed9c68932","type":"invalid_request_error"}`

	deepSeekCustomRefusal = `{"error":{"message":"Unsupported custom tool: 'exec'. Only 'apply_patch' is supported.","type":"invalid_request_error","param":null,"code":null}}`

	unapproved = `{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`

	protection502 = `{"error":{"message":"response protection is unavailable","type":"server_error"}}`

	zdrProvider422 = `{"error":{"message":"This model has no zero-data-retention upstream. Remove the x-cmd-zdr header or choose a different model.","type":"invalid_request_error","code":"cmd_zdr_no_providers"}}`
	zdrGo400       = `{"error":{"message":"This model has no zero-data-retention upstream. Disable CMD_ZDR or pick a different model.","type":"cmd_zdr_no_providers","code":400}}`

	typesafe400 = `{"detail":"Noul question must have criteria or instructions: positive"}`
	typesafe422 = `{"detail":[{"type":"model_attributes_type","loc":["body","questions","positive","noul","criteria"],"msg":"Input should be a valid dictionary or object to extract fields from","input":"..."}]}`

	edgeBlockPage = `<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>405</title></head>
<body><div class="main"><h1>Sorry, your request has been blocked due to unusual activity.</h1>
<p>Request ID: 0bd6a2b417592xxxx</p>
<a href="https://errors.aliyun.com/error/405?code=blocked">errors.aliyun.com</a></div></body></html>`

	blockedHint = `{"error":{"message":"the provider's network firewall blocked requests from this IP; wait a while, or switch to another network or proxy"}}`
)

func TestRequestAtFault(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"shape: failed to deserialize", 422, grokShape422, true},
		{"shape: unknown parameter", 400, `{"error":{"message":"Unknown parameter: 'reasoning.summary'.","code":"unknown_parameter"}}`, true},
		{"shape: unsaid trace id", 400, commandCodeBare400, true},
		{"shape: custom tool refused", 400, deepSeekCustomRefusal, true},
		{"shape: wrong endpoint", 400, `{"error":{"message":"gpt-6.1-sol requires Responses for tool calls; this account only supports Chat Completions"}}`, true},

		{"shape with quota words", 400, `{"error":{"message":"Unknown parameter: 'x'. Your quota is exceeded"}}`, false},

		{"shape words on a 404", 404, grokShape422, false},

		{"prompt refused 403", 403, unapproved, true},
		{"prompt refused 400", 400, unapproved, true},

		{"protection 502", 502, protection502, true},

		{"zdr 422", 422, zdrProvider422, true},
		{"zdr 400", 400, zdrGo400, true},

		{"typesafe measured 400", 400, typesafe400, true},
		{"typesafe measured 422", 422, typesafe422, true},
		{"overflowed 400", 400, `{"error":{"message":"This model's maximum context length is 8192 tokens","code":"context_length_exceeded"}}`, true},
		{"overflowed 413", 413, `{"error":{"message":"prompt is too long"}}`, true},
		{"magpie invalid option 400", 400, `{"error":{"message":"Invalid option: expected one of \"low\"|\"medium\"|\"high\"|\"xhigh\"|\"max\"","type":"invalid_request_error","param":"reasoning_effort"}}`, true},
		{"413 plain", 413, `{"error":{"message":"Payload Too Large"}}`, true},
		{"below 400", 302, ``, true},
		{"protection words below 400", 200, protection502, true},
		{"block hint alone 405", 405, blockedHint, true},

		{"401", 401, `{"detail":"Invalid API key"}`, false},
		{"402", 402, `{"detail":"Payment Required"}`, false},
		{"403 plain", 403, `{"detail":"Forbidden"}`, false},
		{"404", 404, `{"detail":"Not Found"}`, false},
		{"408", 408, `{"detail":"Request Timeout"}`, false},
		{"429", 429, `{"detail":"Too Many Requests"}`, false},
		{"500", 500, `{"detail":"Internal Server Error"}`, false},
		{"529", 529, `{"detail":{"error_type":"overloaded_error","message":"Overloaded"}}`, false},

		{"410 retired", 410, `{"error":{"message":"The model x has been deprecated"}}`, false},

		{"405 block page", 405, edgeBlockPage, false},
		{"405 blocked words", 405, `request has been blocked`, false},

		{"400 quota", 400, `{"error":{"message":"You exceeded your current quota"}}`, false},
		{"400 quota escaped", 400, "{\"error\":{\"message\":\"\\u4eca\\u65e5\\u989d\\u5ea6\\u5df2\\u7528\\u5b8c\"}}", false},
		{"400 model_not_found", 400, `{"error":{"message":"The model 'x' does not exist","code":"model_not_found"}}`, false},
		{"400 region", 400, `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`, false},
		{"422 wrong endpoint said with model words", 422, `{"error":{"message":"Model grok-4.7 is not supported for format anthropic"}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RequestAtFault(tc.status, []byte(tc.body)); got != tc.want {
				t.Errorf("RequestAtFault(%d, %s) = %v, want %v", tc.status, tc.body, got, tc.want)
			}
		})
	}
}

func TestRetryableEdgeBlockedPatternOnly(t *testing.T) {
	if retryable(405, []byte(blockedHint)) {
		t.Error("retryable on BlockedHint alone, want false")
	}
	if !retryable(405, []byte(edgeBlockPage)) {
		t.Error("retryable on the block page false, want true")
	}
}
