package chatanthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

const ID = "chat-anthropic"

const (
	sourceProtocol = "openai-chat"
	targetProtocol = "anthropic-messages"
)

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"translator"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Translator(sourceProtocol, targetProtocol, translator{})
	if err != nil {
		return fmt.Errorf("%s: register translator: %w", ID, err)
	}
	ctx.OnDispose(undo)
	return nil
}

func checkConfig(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return fmt.Errorf("%s: takes no configuration (only null or {}): %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: configuration has data after its JSON value", ID)
	}
	return nil
}

type translator struct{}

var _ contract.Translator = translator{}

func (translator) Request(ctx context.Context, _ *contract.Call, try *contract.Attempt, _ []byte) ([]byte, error) {
	if try == nil {
		return nil, &contract.InternalError{Message: ID + ": missing attempt"}
	}
	r, ok := try.Request.IR.(*ir.Request)
	if !ok || r == nil {
		return nil, &contract.InternalError{Message: ID + ": expected chat request IR"}
	}
	if feature := unsupported(r); feature != "" {
		return nil, &contract.Unsupported{Feature: feature}
	}
	logDropped(ctx, r)
	body, err := anthropicBody(r, try.Target.Model)
	if err != nil {
		return nil, &contract.InternalError{Message: ID + ": render request", Err: err}
	}
	return body, nil
}

func unsupported(r *ir.Request) string {
	get := func(field string) gjson.Result { return gjson.ParseBytes(r.Extra[field]) }
	if get("n").Float() > 1 {
		return "n"
	}
	if get("logprobs").Bool() {
		return "logprobs"
	}
	if _, present := r.Extra["top_logprobs"]; present {
		return "top_logprobs"
	}
	if len(get("logit_bias").Map()) > 0 {
		return "logit_bias"
	}
	for _, modality := range get("modalities").Array() {
		if modality.String() == "audio" {
			return "modalities"
		}
	}
	if _, present := r.Extra["audio"]; present {
		return "audio"
	}
	return ""
}

func logDropped(ctx context.Context, r *ir.Request) {
	log := func(field string) {
		slog.DebugContext(ctx, "translator dropped request field", "plugin", ID, "field", field)
	}
	for _, field := range []string{"seed", "presence_penalty", "frequency_penalty", "user", "store", "metadata"} {
		if _, present := r.Extra[field]; present {
			log(field)
		}
	}
	if r.CacheKey != "" {
		log("prompt_cache_key")
	}
	if r.Tier != "" {
		log("service_tier")
	}
	if _, present := r.Extra["stream_options"]; r.IncludeUsage || present {
		log("stream_options")
	}
	for _, tool := range r.Tools {
		if tool.Strict {
			log("tools.strict")
			break
		}
	}
}

func (translator) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	return responseTranslator{}, nil
}

type responseTranslator struct{}

var _ contract.ResponseTranslator = responseTranslator{}

func (responseTranslator) Event(_ context.Context, ev contract.Event) ([]contract.Event, error) {
	if _, ok := ev.Payload.(ir.Event); !ok {
		return nil, &contract.InternalError{Message: ID + ": expected chat event IR"}
	}
	ev.Raw, ev.Protocol = nil, ""

	return []contract.Event{ev}, nil
}

func (responseTranslator) Result(_ context.Context, res *contract.Result) (*contract.Result, error) {
	if res == nil {
		return nil, &contract.InternalError{Message: ID + ": missing result"}
	}
	if _, ok := res.Payload.(ir.Result); !ok {
		return nil, &contract.InternalError{Message: ID + ": expected chat result IR"}
	}
	out := *res
	out.Raw, out.Protocol = nil, ""
	return &out, nil
}
