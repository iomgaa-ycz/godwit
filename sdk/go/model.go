package godwit

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Message is one entry of a chat conversation.
//
// Content is a string or a list of content parts; nil leaves the field out. Extra
// holds further fields such as tool_calls, tool_call_id or name.
type Message struct {
	Role    string
	Content any
	Extra   map[string]any
}

// ChatRequest is a non-streaming chat call.
//
// Extra holds further fields of the request body such as temperature, max_tokens or
// tools, sent as they are. It must not hold model, messages or stream.
//
// Project, Policy and Deadline override the defaults of the client for this call;
// nil keeps the default. Deadline limits the whole call including resent attempts:
// each attempt tells the gateway how much is left, and the client itself gives up
// 30 seconds after the deadline.
type ChatRequest struct {
	Model    string
	Messages []Message
	Extra    map[string]any
	Project  *string
	Policy   *string
	Deadline *time.Duration
}

// SystemOneRequest is a SystemOne call. Project, Policy and Deadline work as in
// [ChatRequest].
type SystemOneRequest struct {
	Model     string
	State     any
	Questions any
	Project   *string
	Policy    *string
	Deadline  *time.Duration
}

// Identity tells how the gateway served a model call, from the headers of the
// answer. A field is empty when its header is missing.
//
// CallID finds the call in [Admin.Call]. GatewayModel is the model name the gateway
// resolved and UpstreamModel the one it sent upstream.
type Identity struct {
	CallID            string
	Policy            string
	GatewayModel      string
	UpstreamModel     string
	Account           string
	UpstreamRequestID string
}

// ChatResponse is the answer to a chat call, with the first choice taken apart.
//
// Text is nil when the message has no content, for example with tool calls. A token
// count is nil when the upstream did not report it. Attempts is the number of
// attempts the client made. Raw is the whole answer body.
type ChatResponse struct {
	Identity

	Text            *string
	FinishReason    *string
	InputTokens     *int64
	OutputTokens    *int64
	CacheReadTokens *int64
	Model           string
	Attempts        int
	Raw             json.RawMessage
}

// SystemOneResponse is the answer to a SystemOne call. Answers holds the answer to
// each question; the other fields work as in [ChatResponse].
type SystemOneResponse struct {
	Identity

	Answers      map[string]json.RawMessage
	InputTokens  *int64
	OutputTokens *int64
	Model        string
	Attempts     int
	Raw          json.RawMessage
}

type chatBody struct {
	Model   string            `json:"model"`
	Choices []json.RawMessage `json:"choices"`
	Usage   struct {
		Input   *int64 `json:"prompt_tokens,omitzero"`
		Output  *int64 `json:"completion_tokens,omitzero"`
		Details struct {
			Cached *int64 `json:"cached_tokens,omitzero"`
		} `json:"prompt_tokens_details,omitzero"`
	} `json:"usage,omitzero"`
}

type chatChoice struct {
	Message struct {
		Content *string `json:"content,omitzero"`
	} `json:"message"`
	FinishReason *string `json:"finish_reason"`
}

type systemOneBody struct {
	Model   string                     `json:"model"`
	Answers map[string]json.RawMessage `json:"answers"`
	Usage   struct {
		Input  *int64 `json:"input_tokens,omitzero"`
		Output *int64 `json:"output_tokens,omitzero"`
	} `json:"usage,omitzero"`
}

// Chat makes a non-streaming chat call.
func (c *Client) Chat(ctx context.Context, request ChatRequest) (*ChatResponse, error) {
	body := map[string]any{"model": request.Model}
	messages := make([]map[string]any, 0, len(request.Messages))
	for _, message := range request.Messages {
		fields := map[string]any{"role": message.Role}
		if message.Content != nil {
			fields["content"] = message.Content
		}
		if err := merge(fields, message.Extra); err != nil {
			return nil, err
		}
		messages = append(messages, fields)
	}
	body["messages"] = messages
	if _, stream := request.Extra["stream"]; stream {
		return nil, argumentError("streaming is not supported")
	}
	if err := merge(body, request.Extra); err != nil {
		return nil, err
	}
	settings, err := c.defaults.override(request.Project, request.Policy, request.Deadline)
	if err != nil {
		return nil, err
	}
	got, attempts, err := c.callModel(ctx, "chat", "/v1/chat/completions", body, settings)
	if err != nil {
		return nil, err
	}
	var parsed chatBody
	var choice chatChoice
	err = decodeBody(got.body, &parsed)
	if err == nil && len(parsed.Choices) == 0 {
		err = errors.New(".choices: empty")
	}
	if err == nil {
		err = decodeBody(parsed.Choices[0], &choice)
	}
	if err == nil {
		err = countable(parsed.Usage.Input, parsed.Usage.Output, parsed.Usage.Details.Cached)
	}
	if err != nil {
		return nil, formatError(got, c.redactor, attempts, err)
	}
	return &ChatResponse{
		Identity:        identity(got.header),
		Text:            choice.Message.Content,
		FinishReason:    choice.FinishReason,
		InputTokens:     parsed.Usage.Input,
		OutputTokens:    parsed.Usage.Output,
		CacheReadTokens: parsed.Usage.Details.Cached,
		Model:           parsed.Model,
		Attempts:        attempts,
		Raw:             got.body,
	}, nil
}

// SystemOne makes a SystemOne call.
func (c *Client) SystemOne(ctx context.Context, request SystemOneRequest) (*SystemOneResponse, error) {
	settings, err := c.defaults.override(request.Project, request.Policy, request.Deadline)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": request.Model, "state": request.State, "questions": request.Questions}
	got, attempts, err := c.callModel(ctx, "systemone", "/v1/systemone", body, settings)
	if err != nil {
		return nil, err
	}
	var parsed systemOneBody
	err = decodeBody(got.body, &parsed)
	if err == nil {
		err = countable(parsed.Usage.Input, parsed.Usage.Output)
	}
	if err != nil {
		return nil, formatError(got, c.redactor, attempts, err)
	}
	return &SystemOneResponse{
		Identity:     identity(got.header),
		Answers:      parsed.Answers,
		InputTokens:  parsed.Usage.Input,
		OutputTokens: parsed.Usage.Output,
		Model:        parsed.Model,
		Attempts:     attempts,
		Raw:          got.body,
	}, nil
}

func (c *Client) callModel(
	ctx context.Context, operation, target string, body map[string]any, settings controls,
) (*answer, int, error) {
	apiKey := c.apiKey.value()
	if apiKey == "" {
		return nil, 0, argumentError("Options.APIKey is required for model calls")
	}
	encoded, err := encodeBody(body)
	if err != nil {
		return nil, 0, err
	}
	headers := settings.headers()
	headers.Set("Authorization", "Bearer "+apiKey)
	got, attempts, err := c.send(ctx, &request{
		operation: operation,
		method:    http.MethodPost,
		target:    target,
		headers:   headers,
		body:      encoded,
		deadline:  settings.deadline,
		resend:    true,
		redactor:  c.redactor,
	})
	if err != nil {
		return nil, attempts, err
	}
	if !got.success() {
		failure := modelError(got, c.redactor)
		failure.Attempts = attempts
		return nil, attempts, failure
	}
	return got, attempts, nil
}

func merge(fields, extra map[string]any) error {
	for name := range extra {
		if _, taken := fields[name]; taken {
			return argumentError("Extra must not set %s", name)
		}
	}
	maps.Copy(fields, extra)
	return nil
}

func countable(counts ...*int64) error {
	for _, count := range counts {
		if count != nil && *count < 0 {
			return errors.New(".usage: negative token count")
		}
	}
	return nil
}

func formatError(got *answer, redact *redactor, attempts int, cause error) *Error {
	failure := answerError(ErrResponseFormat, got, redact, "")
	failure.Attempts = attempts
	failure.detail = redact.text(cause.Error())
	return failure
}

func identity(headers http.Header) Identity {
	requestID := headers.Get("Request-Id")
	if requestID == "" {
		requestID = headers.Get("X-Request-Id")
	}
	if requestID == "" {
		for _, name := range slices.Sorted(maps.Keys(headers)) {
			lower := strings.ToLower(name)
			if strings.HasSuffix(lower, "-request-id") && !strings.HasPrefix(lower, "x-godwit-") {
				requestID = headers.Get(name)
				break
			}
		}
	}
	return Identity{
		CallID:            headers.Get("X-Godwit-Call-Id"),
		Policy:            headers.Get("X-Godwit-Policy"),
		GatewayModel:      headers.Get("X-Godwit-Model"),
		UpstreamModel:     headers.Get("X-Godwit-Upstream-Model"),
		Account:           headers.Get("X-Godwit-Account"),
		UpstreamRequestID: requestID,
	}
}
