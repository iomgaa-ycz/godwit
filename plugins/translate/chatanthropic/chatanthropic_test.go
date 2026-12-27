package chatanthropic

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestResponseEventRetainsIRUsageAndClass(t *testing.T) {
	rt, err := (translator{}).Response(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	usage := contract.Usage{"input_tokens": {Value: 7, Source: contract.SourceMeasured}, "output_tokens": {Value: 3, Source: contract.SourceMeasured}}
	events := []contract.Event{
		{Class: contract.EventMetadata, Payload: ir.Event{Kind: ir.KStart, MsgID: "m", Model: "upstream"}, Usage: usage},
		{Class: contract.EventThinking, Payload: ir.Event{Kind: ir.KThink, Text: "thought"}},
		{Class: contract.EventContent, Payload: ir.Event{Kind: ir.KText, Text: "answer"}},
		{Class: contract.EventIrreversible, Payload: ir.Event{Kind: ir.KToolStart, ID: "c", Name: "f"}},
		{Class: contract.EventIrreversible, Payload: ir.Event{Kind: ir.KToolArgs, Text: `{"x":1}`}},
		{Class: contract.EventUsage, Payload: ir.Event{Kind: ir.KUsage, Usage: ir.Usage{Output: 3}}, Usage: usage},
		{Class: contract.EventEnd, Payload: ir.Event{Kind: ir.KStop, Stop: "tool", FinishRaw: "tool_use"}, FinishReason: "tool_use"},
	}
	var translated []contract.Event
	for _, ev := range events {
		ev.Raw, ev.Protocol = []byte("upstream-frame"), "anthropic-messages"
		got, err := rt.Event(context.Background(), ev)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			t.Fatalf("one input event became %d", len(got))
		}
		if got[0].Raw != nil || got[0].Protocol != "" {
			t.Error("upstream bytes or protocol leaked")
		}
		want := ev
		want.Raw, want.Protocol = nil, ""
		if !reflect.DeepEqual(got[0], want) {
			t.Error("response translation changed IR, usage, finish reason or class")
		}
		if string(ev.Raw) != "upstream-frame" || ev.Protocol != "anthropic-messages" {
			t.Error("input event was mutated")
		}
		translated = append(translated, got...)
	}
	for i, ev := range translated {
		if (ev.Class == contract.EventEnd) != (i == len(translated)-1) {
			t.Error("end event is not unique and last")
		}
	}
}

func TestResponseResultRetainsIRUsageAndQuota(t *testing.T) {
	rt, err := (translator{}).Response(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := &contract.Result{
		Raw: []byte("upstream-result"), Protocol: "anthropic-messages",
		Payload: ir.Result{ID: "m", Model: "upstream", Parts: []ir.Part{{Kind: ir.Text, Text: "answer"}}, Stop: "stop", FinishRaw: "end_turn", Usage: ir.Usage{Input: 7, Output: 3}},
		Usage:   contract.Usage{"input_tokens": {Value: 7, Source: contract.SourceMeasured}, "output_tokens": {Value: 3, Source: contract.SourceMeasured}}, FinishReason: "end_turn", Quota: &contract.QuotaSignal{},
	}
	before := *res
	got, err := rt.Result(context.Background(), res)
	if err != nil {
		t.Fatal(err)
	}
	if got == res {
		t.Error("result was not copied before clearing wire fields")
	}
	want := before
	want.Raw, want.Protocol = nil, ""
	if !reflect.DeepEqual(got, &want) {
		t.Error("result IR, usage, quota or finish reason changed")
	}
	if !reflect.DeepEqual(*res, before) {
		t.Error("input result changed")
	}
}

func TestResponseRejectsWrongIR(t *testing.T) {
	rt, err := (translator{}).Response(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []any{nil, "wrong", &ir.Event{}} {
		got, err := rt.Event(context.Background(), contract.Event{Payload: p, Class: contract.EventContent})
		var internal *contract.InternalError
		if !errors.As(err, &internal) || got != nil {
			t.Error("wrong event IR did not produce InternalError")
		}
	}
	for _, res := range []*contract.Result{nil, {Payload: nil}, {Payload: "wrong"}, {Payload: &ir.Result{}}} {
		got, err := rt.Result(context.Background(), res)
		var internal *contract.InternalError
		if !errors.As(err, &internal) || got != nil {
			t.Error("wrong result IR did not produce InternalError")
		}
	}
}

type fakeCtx struct {
	contract.Ctx
	config json.RawMessage
	reg    *fakeRegistry
	undo   contract.Undo
}

func (c *fakeCtx) Config() json.RawMessage     { return c.config }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(f func())          { c.undo = f }

type fakeRegistry struct {
	contract.Registry
	from, to   string
	translator contract.Translator
	fail       error
	disposed   bool
}

func (r *fakeRegistry) Translator(from, to string, tr contract.Translator) (contract.Undo, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	r.from, r.to, r.translator = from, to, tr
	return func() { r.disposed = true }, nil
}

func TestApplyRegistersTranslator(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", " {} "} {
		c := &fakeCtx{config: json.RawMessage(raw), reg: &fakeRegistry{}}
		if err := apply(c); err != nil {
			t.Fatal(err)
		}
		if c.reg.from != "openai-chat" || c.reg.to != "anthropic-messages" || c.reg.translator == nil || c.undo == nil {
			t.Fatal("translator not registered under protocol pair")
		}
		c.undo()
		if !c.reg.disposed {
			t.Error("dispose did not remove translator")
		}
	}
	var found bool
	for _, m := range contract.Registered() {
		if m.ID == "chat-anthropic" {
			found = true
		}
	}
	if !found {
		t.Error("plugin manifest not registered")
	}
}

func TestApplyRejectsSettingsAndRegistrationFailure(t *testing.T) {
	for _, raw := range []string{`{"unknown":1}`, `[]`, `1`, `{} {}`, `{`} {
		c := &fakeCtx{config: json.RawMessage(raw), reg: &fakeRegistry{}}
		if err := apply(c); err == nil {
			t.Error("bad configuration accepted")
		}
		if c.reg.translator != nil || c.undo != nil {
			t.Error("bad configuration registered translator")
		}
	}
	failure := errors.New("registration failed")
	c := &fakeCtx{reg: &fakeRegistry{fail: failure}}
	if err := apply(c); !errors.Is(err, failure) {
		t.Error("registration failure not preserved")
	}
	if c.undo != nil {
		t.Error("failed registration installed disposal")
	}
}
