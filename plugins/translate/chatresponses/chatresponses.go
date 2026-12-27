package chatresponses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

const ID = "chat-responses"

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"translator"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	raw := ctx.Config()
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&struct{}{}); err != nil {
			return fmt.Errorf("%s: takes no configuration: %w", ID, err)
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			return fmt.Errorf("%s: configuration has trailing data", ID)
		}
	}
	undo, err := ctx.Registry().Translator("openai-chat", "openai-responses", translator{})
	if err != nil {
		return fmt.Errorf("%s: register translator: %w", ID, err)
	}
	ctx.OnDispose(undo)
	return nil
}

type translator struct{}

func (translator) Request(ctx context.Context, _ *contract.Call, try *contract.Attempt, original []byte) ([]byte, error) {
	if try == nil {
		return nil, &contract.InternalError{Message: ID + ": missing attempt"}
	}
	r, ok := try.Request.IR.(*ir.Request)
	if !ok || r == nil {
		return nil, &contract.InternalError{Message: ID + ": expected Chat request IR"}
	}
	if f := unsupported(r); f != "" {
		return nil, &contract.Unsupported{Feature: f}
	}
	if _, err := names(r); err != nil {
		return nil, err
	}
	logDropped(ctx, r, original)
	body, err := requestBody(r, try.Target.Model)
	if err != nil {
		return nil, &contract.InternalError{Message: ID + ": render request", Err: err}
	}
	return body, nil
}

func unsupported(r *ir.Request) string {
	get := func(k string) gjson.Result { return gjson.ParseBytes(r.Extra[k]) }
	if get("n").Float() > 1 {
		return "n"
	}
	if get("logprobs").Bool() {
		return "logprobs"
	}
	if _, ok := r.Extra["top_logprobs"]; ok {
		return "top_logprobs"
	}
	if len(get("logit_bias").Map()) > 0 {
		return "logit_bias"
	}
	for _, m := range get("modalities").Array() {
		if m.String() == "audio" {
			return "modalities"
		}
	}
	if _, ok := r.Extra["audio"]; ok {
		return "audio"
	}
	return ""
}

func logDropped(ctx context.Context, r *ir.Request, original []byte) {
	fields := map[string]bool{"max_tokens": r.MaxTokens != 0 && !gjson.GetBytes(original, "max_completion_tokens").Exists(), "temperature": r.Temp != nil, "top_p": r.TopP != nil, "stop": len(r.Stop) > 0, "service_tier": r.Tier != "", "stream_options": r.IncludeUsage}
	for _, k := range []string{"max_tokens", "max_completion_tokens", "temperature", "top_p", "stop", "seed", "presence_penalty", "frequency_penalty", "user", "store", "metadata", "service_tier", "stream_options", "web_search_options"} {
		_, extra := r.Extra[k]
		if fields[k] || extra || gjson.GetBytes(original, k).Exists() {
			slog.DebugContext(ctx, "translator dropped request field", "plugin", ID, "field", k)
		}
	}
}

func (translator) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	return responseTranslator{}, nil
}

type responseTranslator struct{}

func (responseTranslator) Event(_ context.Context, ev contract.Event) ([]contract.Event, error) {
	if _, ok := ev.Payload.(ir.Event); !ok {
		return nil, &contract.InternalError{Message: ID + ": expected Chat event IR"}
	}
	ev.Raw, ev.Protocol = nil, ""
	return []contract.Event{ev}, nil
}

func (responseTranslator) Result(_ context.Context, res *contract.Result) (*contract.Result, error) {
	if res == nil {
		return nil, &contract.InternalError{Message: ID + ": missing result"}
	}
	if _, ok := res.Payload.(ir.Result); !ok {
		return nil, &contract.InternalError{Message: ID + ": expected Chat result IR"}
	}
	out := *res
	out.Raw, out.Protocol = nil, ""
	return &out, nil
}

func names(r *ir.Request) (map[string]string, error) {
	back := map[string]string{}
	add := func(n string) error {
		w := wireName(n)
		if old, ok := back[w]; ok && old != n {
			return &contract.Unsupported{Feature: "tools"}
		}
		back[w] = n
		return nil
	}
	for _, t := range r.Tools {
		if err := add(t.Name); err != nil {
			return nil, err
		}
	}
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if p.Kind == ir.ToolCall {
				if err := add(p.Name); err != nil {
					return nil, err
				}
			}
		}
	}
	if n, ok := strings.CutPrefix(r.ToolChoice, "name:"); ok {
		if err := add(n); err != nil {
			return nil, err
		}
	}
	return back, nil
}
