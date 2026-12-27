package contract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const streamProto = "fake-stream"

type streamIR struct {
	Model      string `json:"model"`
	Stream     bool   `json:"stream,omitempty"`
	Session    string `json:"session,omitempty"`
	Prompt     string `json:"prompt"`
	Structured bool   `json:"structured,omitempty"`

	Feedback string `json:"feedback,omitempty"`

	Assistant *streamMessage `json:"assistant,omitempty"`

	Resume bool `json:"resume,omitempty"`
}

type streamMessage struct {
	Thinking string `json:"thinking,omitempty"`
	Text     string `json:"text,omitempty"`
}

type streamDelta struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type streamIngress struct{ kind string }

var (
	_ contract.Ingress       = (*streamIngress)(nil)
	_ contract.StreamIngress = (*streamIngress)(nil)
)

func (*streamIngress) Protocol() string { return streamProto }

func callerKeys(r *http.Request) []contract.Credential {
	var keys []contract.Credential
	var seen []string
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(seen, v) {
			seen = append(seen, v)
			keys = append(keys, contract.NewCredential([]byte(v)))
		}
	}
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	add(bearer)
	add(r.Header.Get("X-Api-Key"))
	return keys
}

func (in *streamIngress) Receive(_ context.Context, r *http.Request) (contract.Envelope, error) {
	controls, err := contract.ParseControls(r.Header)
	if err != nil {
		return contract.Envelope{}, &contract.Reject{Status: http.StatusBadRequest, Message: "bad control header", Err: err}
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return contract.Envelope{}, fmt.Errorf("read the request body: %w", err)
	}
	return contract.Envelope{
		Kind: in.kind, Keys: callerKeys(r), Header: contract.EnvelopeHeader(r.Header),
		Controls: controls, Body: body,
	}, nil
}

func (*streamIngress) Decode(_ context.Context, env *contract.Envelope, body []byte) (contract.Decoded, error) {
	var ir streamIR
	if err := json.Unmarshal(body, &ir); err != nil || ir.Model == "" {
		return contract.Decoded{}, &contract.Reject{Status: http.StatusBadRequest, Message: "malformed request", Err: err}
	}
	if ir.Session == "" {
		ir.Session = env.Header.Get("X-Session-Id")
	}
	return contract.Decoded{IR: &ir, Model: ir.Model, Stream: ir.Stream, Session: ir.Session}, nil
}

func (*streamIngress) Encode(_ context.Context, _ *contract.Call, ir any) ([]byte, error) {
	r, ok := ir.(*streamIR)
	if !ok {
		return nil, &contract.InternalError{Message: fmt.Sprintf("stream ingress got an IR of type %T", ir)}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encode the IR: %w", err)
	}
	return b, nil
}

func (*streamIngress) WriteResult(_ context.Context, w http.ResponseWriter, _ *contract.Call, res *contract.Result) error {
	body := res.Raw
	if res.Protocol != streamProto {
		var err error
		if body, err = json.Marshal(res.Payload); err != nil {
			return fmt.Errorf("encode the result: %w", err)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	return write(w, body)
}

func (*streamIngress) OpenStream(_ context.Context, w http.ResponseWriter, _ *contract.Call) (contract.StreamWriter, error) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	return &streamWriter{w: w}, nil
}

func (*streamIngress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	return writeOutcome(w, o)
}

type streamWriter struct {
	w      http.ResponseWriter
	closed bool
}

var _ contract.StreamWriter = (*streamWriter)(nil)

var errWriteAfterClose = errors.New("stream writer used after Close")

func (sw *streamWriter) Event(_ context.Context, ev contract.Event) error {
	if sw.closed {
		return errWriteAfterClose
	}
	frame := ev.Raw
	switch {
	case ev.Protocol == streamProto && len(frame) == 0:

		return nil
	case ev.Protocol == "":
		var err error
		if frame, err = json.Marshal(ev.Payload); err != nil {
			return fmt.Errorf("encode the event: %w", err)
		}
	case ev.Protocol != streamProto:

		return &contract.InternalError{Message: fmt.Sprintf("stream writer got an event of protocol %q", ev.Protocol)}
	}
	if err := write(sw.w, []byte("data: "+string(frame)+"\n\n")); err != nil {
		return err
	}
	if ev.Class == contract.EventEnd {
		return write(sw.w, []byte("data: [DONE]\n\n"))
	}
	return nil
}

func (sw *streamWriter) KeepAlive(context.Context) error {
	if sw.closed {
		return errWriteAfterClose
	}
	return write(sw.w, []byte(": keepalive\n\n"))
}

func (sw *streamWriter) Fail(_ context.Context, o contract.Outcome) error {
	if sw.closed {
		return errWriteAfterClose
	}

	return write(sw.w, []byte(fmt.Sprintf("data: {\"error\":%q}\n\n", o.Kind)))
}

func (sw *streamWriter) Close() { sw.closed = true }

func writeOutcome(w http.ResponseWriter, o contract.Outcome) error {
	if o.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((o.RetryAfter+time.Second-1)/time.Second)))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(o.StatusCode())
	b, err := json.Marshal(map[string]string{"error": string(o.Kind), "message": o.Message})
	if err != nil {
		return fmt.Errorf("encode the outcome: %w", err)
	}
	return write(w, b)
}

func write(w io.Writer, b []byte) error {
	if _, err := w.Write(b); err != nil {
		return fmt.Errorf("write the reply: %w", err)
	}
	return nil
}

type streamKind struct{}

var (
	_ contract.Kind            = (*streamKind)(nil)
	_ contract.CacheableKind   = (*streamKind)(nil)
	_ contract.ContinuableKind = (*streamKind)(nil)
)

func (*streamKind) Capabilities() contract.Capabilities {
	return contract.Capabilities{Streamable: true}
}

func (*streamKind) Measures() []contract.Measure { return tokenMeasures }

func (*streamKind) Defaults() contract.GovernanceDefaults {
	return contract.GovernanceDefaults{Retries: 3, BackoffBase: 2 * time.Second}
}

func (*streamKind) Estimate(_ context.Context, call *contract.Call) (contract.Usage, error) {
	return contract.Usage{"input_tokens": {Value: float64(len(call.Body) / 4), Source: contract.SourceEstimated}}, nil
}

func (*streamKind) Complete(ctx context.Context, call *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
	ir, ok := call.IR.(*streamIR)
	if !ok {
		return contract.Answer{}, &contract.InternalError{Message: fmt.Sprintf("stream kind got an IR of type %T", call.IR)}
	}
	text, err := answerText(ans)
	if err != nil {
		return contract.Answer{}, err
	}
	if text == "" && !hasClass(ans.Events, contract.EventIrreversible) {
		return contract.Answer{}, &contract.Failure{Category: contract.Transient, Message: "the upstream produced nothing"}
	}
	if !ir.Structured || json.Valid([]byte(text)) {
		return ans, nil
	}

	if call.Stream || sub == nil {
		return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid, Message: "structured output does not parse"}
	}
	again := *ir
	again.Feedback = "your last answer was not valid JSON: " + text
	res, err := sub.SubAttempt(ctx, &again)
	if err != nil {
		return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
	}
	reasked := contract.Answer{Result: res}
	if t, err := answerText(reasked); err != nil || !json.Valid([]byte(t)) {
		return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid, Message: "structured output does not parse after a re-ask"}
	}
	return reasked, nil
}

func answerText(ans contract.Answer) (string, error) {
	if ans.Result != nil {
		d, ok := ans.Result.Payload.(streamDelta)
		if !ok {
			return "", &contract.InternalError{Message: fmt.Sprintf("result payload of type %T", ans.Result.Payload)}
		}
		return d.Text, nil
	}
	var b strings.Builder
	for _, ev := range ans.Events {
		if ev.Class != contract.EventContent {
			continue
		}
		d, ok := ev.Payload.(streamDelta)
		if !ok {
			return "", &contract.InternalError{Message: fmt.Sprintf("event payload of type %T", ev.Payload)}
		}
		b.WriteString(d.Text)
	}
	return b.String(), nil
}

func hasClass(evs []contract.Event, c contract.EventClass) bool {
	for _, ev := range evs {
		if ev.Class == c {
			return true
		}
	}
	return false
}

func (*streamKind) CacheKey(_ context.Context, call *contract.Call) (string, error) {
	ir, ok := call.IR.(*streamIR)
	if !ok {
		return "", &contract.InternalError{Message: fmt.Sprintf("stream kind got an IR of type %T", call.IR)}
	}
	return strings.Join([]string{call.Caller.Tenant, call.Controls.CacheNamespace, ir.Model, ir.Prompt}, "\x00"), nil
}

func (*streamKind) Storable(_ context.Context, _ *contract.Call, ans contract.Answer) (bool, error) {
	text, err := answerText(ans)
	if err != nil {
		return false, err
	}
	finish := ""
	if ans.Result != nil {
		finish = ans.Result.FinishReason
	}
	for _, ev := range ans.Events {
		if ev.Class == contract.EventEnd {
			finish = ev.FinishReason
		}
	}
	return text != "" && finish == "stop", nil
}

func (*streamKind) Summarize(_ context.Context, _ *contract.Call, events []contract.Event) (*contract.Result, error) {
	res := &contract.Result{}
	text, err := answerText(contract.Answer{Events: events})
	if err != nil {
		return nil, err
	}
	res.Payload = streamDelta{Type: "text", Text: text}
	for _, ev := range events {
		switch ev.Class {
		case contract.EventMetadata, contract.EventUsage:
			res.Usage = contract.MergeUsage(res.Usage, ev.Usage)
		case contract.EventEnd:
			res.FinishReason = ev.FinishReason
		}
	}
	return res, nil
}

func (*streamKind) Replay(_ context.Context, call *contract.Call, cached *contract.Result) (contract.Reply, error) {
	if !call.Stream {
		return contract.Reply{Result: cached}, nil
	}
	return contract.Reply{Stream: &sliceStream{events: []contract.Event{
		{Class: contract.EventContent, Payload: cached.Payload},
		{Class: contract.EventUsage, Usage: cached.Usage},
		{Class: contract.EventEnd, FinishReason: cached.FinishReason},
	}}}, nil
}

func (*streamKind) Continue(_ context.Context, call *contract.Call, forwarded []contract.Event) (any, contract.EventFilter, error) {
	ir, ok := call.IR.(*streamIR)
	if !ok {
		return nil, nil, &contract.InternalError{Message: fmt.Sprintf("stream kind got an IR of type %T", call.IR)}
	}
	var thinking, text strings.Builder
	for _, ev := range forwarded {
		if ev.Class != contract.EventThinking && ev.Class != contract.EventContent {
			continue
		}
		d, ok := ev.Payload.(streamDelta)
		if !ok {
			return nil, nil, &contract.InternalError{Message: fmt.Sprintf("event payload of type %T", ev.Payload)}
		}
		if ev.Class == contract.EventThinking {
			thinking.WriteString(d.Text)
		} else {
			text.WriteString(d.Text)
		}
	}
	again := *ir
	again.Assistant = &streamMessage{Thinking: thinking.String(), Text: text.String()}
	again.Resume = true
	return &again, (&echoFilter{echo: text.String()}).filter, nil
}

type echoFilter struct{ echo, seen string }

func (f *echoFilter) filter(ev contract.Event) ([]contract.Event, error) {
	switch ev.Class {
	case contract.EventThinking:
		return nil, nil
	case contract.EventContent:
		d, ok := ev.Payload.(streamDelta)
		if !ok {
			return nil, &contract.InternalError{Message: fmt.Sprintf("event payload of type %T", ev.Payload)}
		}
		text := f.unecho(d.Text)
		switch text {
		case "":
			return nil, nil
		case d.Text:
			return []contract.Event{ev}, nil
		}
		return []contract.Event{streamFrame(contract.EventContent, streamDelta{Type: d.Type, Text: text})}, nil
	}
	return []contract.Event{ev}, nil
}

func (f *echoFilter) unecho(s string) string {
	if f.echo == "" {
		return s
	}
	f.seen += s
	if len(f.seen) < len(f.echo) && strings.HasPrefix(f.echo, f.seen) {
		return ""
	}
	if strings.HasPrefix(f.seen, f.echo) {
		s = f.seen[len(f.echo):]
	} else {
		s = f.seen
	}
	f.seen, f.echo = "", ""
	return s
}

type streamUpstream struct {
	reply  func(seq int) string
	events []contract.Event
}

var _ contract.Upstream = (*streamUpstream)(nil)

func (*streamUpstream) Protocol() string { return streamProto }

type streamSettings struct {
	Region string `json:"region"`
}

func (*streamUpstream) ParseAccount(raw json.RawMessage) (any, error) {
	var st streamSettings
	if err := decodeStrict(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func decodeStrict(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode the account settings: %w", err)
	}
	if dec.More() {
		return errors.New("decode the account settings: data after the settings")
	}
	return nil
}

func (*streamUpstream) Prefill(_ contract.UpstreamAccount, model string) bool {
	return strings.HasSuffix(model, "-prefill")
}

func streamFrame(class contract.EventClass, d streamDelta) contract.Event {
	raw, err := json.Marshal(d)
	if err != nil {
		panic(err)
	}
	return contract.Event{Class: class, Raw: raw, Protocol: streamProto, Payload: d}
}

func (u *streamUpstream) Send(_ context.Context, call *contract.Call, try *contract.Attempt, account contract.UpstreamAccount) (contract.Reply, error) {
	if string(account.Credential.Reveal()) != "upstream-secret" {
		return contract.Reply{}, &contract.Failure{
			Category: contract.SourceDead, Status: http.StatusUnauthorized, Message: "auth failed",
			Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange, Reason: "auth"},
		}
	}
	if account.Settings != nil {
		if _, ok := account.Settings.(*streamSettings); !ok {
			return contract.Reply{}, &contract.InternalError{Message: fmt.Sprintf("stream upstream got settings of type %T", account.Settings)}
		}
	}
	var req streamIR
	if err := json.Unmarshal(try.Request.Body, &req); err != nil {
		return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest, Message: err.Error()}
	}
	text := "hello"
	if u.reply != nil {
		text = u.reply(try.Seq)
	}
	quota := &contract.QuotaSignal{
		Windows:    []contract.QuotaWindow{{Name: "5h", Used: 12.5, Resets: at.Add(3 * time.Hour), Span: 5 * time.Hour}},
		ObservedAt: at,
	}
	in := float64(len(try.Request.Body) / 4)
	usageAll := contract.Usage{
		"input_tokens":  {Value: in, Source: contract.SourceMeasured},
		"output_tokens": {Value: float64(len(text)), Source: contract.SourceMeasured},
	}
	if !call.Stream {
		raw, err := json.Marshal(streamDelta{Type: "text", Text: text})
		if err != nil {
			return contract.Reply{}, fmt.Errorf("encode the fake reply: %w", err)
		}
		return contract.Reply{Result: &contract.Result{
			Raw: raw, Protocol: streamProto, Payload: streamDelta{Type: "text", Text: text},
			Usage: usageAll, FinishReason: "stop", Quota: quota,
		}}, nil
	}
	if u.events != nil {
		return contract.Reply{Stream: &sliceStream{quota: quota, events: slices.Clone(u.events)}}, nil
	}
	usageEv := streamFrame(contract.EventUsage, streamDelta{Type: "usage"})
	usageEv.Usage = usageAll
	endEv := streamFrame(contract.EventEnd, streamDelta{Type: "stop"})
	endEv.FinishReason = "stop"
	return contract.Reply{Stream: &sliceStream{quota: quota, events: []contract.Event{
		streamFrame(contract.EventMetadata, streamDelta{Type: "start"}),
		streamFrame(contract.EventThinking, streamDelta{Type: "think", Text: "hmm"}),
		streamFrame(contract.EventContent, streamDelta{Type: "text", Text: text}),
		streamFrame(contract.EventIrreversible, streamDelta{Type: "tool_start", Text: "lookup"}),
		usageEv,
		endEv,
	}}}, nil
}
