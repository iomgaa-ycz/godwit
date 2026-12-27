package anthropic

import (
	"context"
	"sync"
	"testing"
)

func TestPrefillRemembersRefusedAccountModel(t *testing.T) {
	const refused = `{"error":{"type":"invalid_request_error","message":"This model does not support assistant message prefill. The conversation must end with a user message."}}`
	for _, tc := range []struct {
		name, messages, reply string
		status                int
		remember              bool
	}{
		{"400 assistant blocks", `[{"role":"assistant","content":[{"type":"text","text":"hel"}]}]`, refused, 400, true},
		{"422 assistant string", `[{"role":"assistant","content":"hel"}]`, refused, 422, true},
		{"case insensitive", `[{"role":"assistant","content":"hel"}]`, `{"error":{"message":"DOES NOT SUPPORT PREFILL"}}`, 400, true},
		{"last message wording", `[{"role":"assistant","content":"hel"}]`, `{"error":{"message":"The last message cannot be from the assistant for a model that does not support prefill"}}`, 400, true},
		{"model turn wording", `[{"role":"assistant","content":"hel"}]`, `{"error":{"message":"Requests ending with a model turn are not supported"}}`, 400, true},
		{"other 400", `[{"role":"assistant","content":"hel"}]`, `{"error":{"message":"invalid temperature"}}`, 400, false},
		{"404 not remembered", `[{"role":"assistant","content":"hel"}]`, refused, 404, false},
		{"user last", `[{"role":"assistant","content":"hel"},{"role":"user","content":"go"}]`, refused, 400, false},
		{"tool call last", `[{"role":"assistant","content":[{"type":"text","text":"hel"},{"type":"tool_use","id":"t","name":"read","input":{}}]}]`, refused, 400, false},
		{"earlier tool call", `[{"role":"assistant","content":[{"type":"tool_use","id":"t"}]},{"role":"assistant","content":"hel"}]`, refused, 400, true},
		{"no messages", `[]`, refused, 400, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAdapter()
			t.Cleanup(a.client.CloseIdleConnections)
			acc := account(t, server(t, tc.status, tc.reply).URL)
			if !a.Prefill(acc, "model-a") {
				t.Error("new account/model must support prefill")
			}
			_, err := a.Send(context.Background(), testCall(true), attempt(`{"model":"alias","messages":`+tc.messages+`}`, "model-a"), acc)
			f := failure(t, err)
			if f.Status != tc.status || string(f.Raw) != tc.reply || f.Header.Get("X-Request-Id") != "upstream-request" {
				t.Error("prefill memory changed the HTTP failure")
			}
			if got := a.Prefill(acc, "model-a"); got == tc.remember {
				t.Errorf("Prefill after refusal = %v, want %v", got, !tc.remember)
			}
			other := acc
			other.ID = "b"
			if !a.Prefill(acc, "model-b") || !a.Prefill(other, "model-a") {
				t.Error("refusal escaped its account/model boundary")
			}
			fresh := newAdapter()
			t.Cleanup(fresh.client.CloseIdleConnections)
			if !fresh.Prefill(acc, "model-a") {
				t.Error("refusal escaped its adapter instance")
			}
		})
	}
}

func TestPrefillConcurrentRefusalMemory(t *testing.T) {
	a := newAdapter()
	t.Cleanup(a.client.CloseIdleConnections)
	acc := account(t, server(t, 422, `{"error":{"message":"does not support prefill"}}`).URL)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			<-start
			_, err := a.Send(context.Background(), testCall(true), attempt(`{"messages":[{"role":"assistant","content":"hel"}]}`, "model-a"), acc)
			if f := failure(t, err); f.Status != 422 {
				t.Error("wrong refusal status")
			}
		})
		wg.Go(func() {
			<-start
			for range 16 {
				a.Prefill(acc, "model-a")
				if !a.Prefill(acc, "other-model") {
					t.Error("concurrent refusal changed another model")
				}
			}
		})
	}
	close(start)
	wg.Wait()
	if a.Prefill(acc, "model-a") {
		t.Error("concurrent refusal was not remembered")
	}
}
