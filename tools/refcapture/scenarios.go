package main

import "encoding/json"

func scenarios() []sample {
	request := `{"model":"qwen3.6-plus","stream":false,"messages":[{"role":"user","content":"hello"}]}`
	normal := "data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"A greeting.\"}}]}\n\n" +
		"data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello.\"}}]}\n\n" +
		"data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":40,\"completion_tokens\":5,\"total_tokens\":45}}\n\n" + "data: [DONE]\n\n"
	tools := "data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_capture\",\"type\":\"function\",\"function\":{\"name\":\"lookup\",\"arguments\":\"{\\\"city\\\":\"}}]}}]}\n\n" +
		"data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"Paris\\\"}\"}}]}}]}\n\n" +
		"data: {\"id\":\"capture\",\"model\":\"qwen3.6-plus\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":40,\"completion_tokens\":5,\"total_tokens\":45}}\n\n" + "data: [DONE]\n\n"
	return []sample{
		{Scenario: "S1", Preset: "qwen-cn", ClientRequest: json.RawMessage(request), UpstreamSSE: normal},
		{Scenario: "S2", Preset: "qwen-cn", ClientRequest: json.RawMessage(`{"model":"qwen3.6-plus","stream":true,"messages":[{"role":"user","content":"hello"}]}`), UpstreamSSE: normal},
		{Scenario: "S3", Preset: "qwen-token-plan", ClientRequest: json.RawMessage(request), UpstreamSSE: normal},
		{Scenario: "S4", Preset: "bailian-token-plan", ClientRequest: json.RawMessage(request), UpstreamSSE: normal},
		{Scenario: "S5", Preset: "qwen-cn", ClientRequest: json.RawMessage(`{"model":"qwen3.6-plus","stream":false,"messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}]}`), UpstreamSSE: tools},
	}
}
