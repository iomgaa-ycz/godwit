package failclass

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPolicyRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"refusal", `{"code":"refusal"}`, "safety filter: refusal"},
		{"content filter", `{"code":"content_filter"}`, "safety filter: content_filter"},
		{"content policy", `{"error":{"code":"content_policy_violation"}}`, "safety filter: content_filter"},
		{"safety", `{"code":"SAFETY"}`, "safety filter: safety"},
		{"prohibited", `{"code":"PROHIBITED_CONTENT"}`, "safety filter: safety"},
		{"blocklist", `{"code":"BLOCKLIST"}`, "safety filter: safety"},
		{"private data", `{"code":"SPII"}`, "safety filter: safety"},
		{"image", `{"code":"IMAGE_SAFETY"}`, "safety filter: safety"},
		{"policy code", `{"error":{"code":"bio_policy","message":"  policy detail  "}}`, "safety filter: bio_policy — policy detail"},
		{"flagged", `{"error":{"code":"invalid_prompt","message":"FLAGGED input"}}`, "safety filter: invalid_prompt — FLAGGED input"},
		{"usage policy", `{"code":"invalid_prompt","message":"usage policies"}`, "safety filter: invalid_prompt — usage policies"},
		{"high risk", `{"message":"  The request was rejected because it was considered high risk  "}`, "safety filter: high risk — The request was rejected because it was considered high risk"},
		{"empty code reads type", `{"error":{"code":"","type":"content_filter"}}`, "safety filter: content_filter"},
		{"numeric code reads type", `{"code":403,"type":"content_filter"}`, "safety filter: content_filter"},
		{"nested object overrides top", `{"code":"bio_policy","error":{"code":"content_filter"}}`, "safety filter: content_filter"},
		{"code precedes type", `{"code":"ordinary","type":"content_filter"}`, ""},
		{"empty nested object overrides top", `{"code":"content_filter","error":{}}`, ""},
		{"ordinary request", `{"error":{"type":"invalid_request_error","message":"missing field"}}`, ""},
		{"invalid prompt alone", `{"code":"invalid_prompt","message":"malformed input"}`, ""},
		{"quoted high risk", `{"message":"quoted: The request was rejected because it was considered high risk"}`, ""},
		{"not JSON", `not JSON`, ""},
		{"case sensitive code", `{"code":"CONTENT_FILTER"}`, ""},
		{"policy pattern anchored", `{"code":"x_bio_policy"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PolicyRefusal([]byte(tc.raw))
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("refusal match or note differs from fixed expectation")
			}
		})
	}
}

func TestPolicyRefusalMessageByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name, message, want string
	}{
		{"at limit", strings.Repeat("a", 300), "safety filter: content_filter — " + strings.Repeat("a", 300)},
		{"over limit", strings.Repeat("a", 301), "safety filter: content_filter — " + strings.Repeat("a", 300) + "…"},

		{"UTF-8 split", strings.Repeat("a", 299) + "界", "safety filter: content_filter — " + strings.Repeat("a", 299) + "\xe7…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]string{"code": "content_filter", "message": tc.message})
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := PolicyRefusal(raw); !ok || got != tc.want {
				t.Fatal("message truncation differs from the byte limit")
			}
		})
	}
}
