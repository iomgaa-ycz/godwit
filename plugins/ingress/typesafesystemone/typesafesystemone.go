package typesafesystemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/callerkeys"
	"github.com/iomgaa-ycz/godwit/internal/ingresskit/reason"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	ID       = "typesafe-systemone"
	Protocol = "typesafe-systemone"
	Kind     = "systemone"
	Path     = "/v1/systemone"
)

const bodyLimit = 16 << 20

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"ingress"}, Builtin: true, Requires: []string{"kind:" + Kind}, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Ingress(contract.Route{Method: http.MethodPost, Path: Path}, ingress{})
	if err != nil {
		return fmt.Errorf("%s: register ingress: %w", ID, err)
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

type ingress struct{}

var _ contract.Ingress = ingress{}

func (ingress) Protocol() string { return Protocol }

func (ingress) Receive(_ context.Context, r *http.Request) (contract.Envelope, error) {
	ctl, err := contract.ParseControls(r.Header)
	if err != nil {
		return contract.Envelope{}, &contract.Reject{Status: http.StatusBadRequest, Message: err.Error(), Err: err}
	}
	keys, err := callerkeys.Parse(r)
	if err != nil {
		return contract.Envelope{}, err //nolint:wrapcheck
	}
	body, err := readBody(r)
	if err != nil {
		return contract.Envelope{}, err
	}
	return contract.Envelope{
		Kind:        Kind,
		Keys:        keys.Keys,
		Header:      contract.EnvelopeHeader(r.Header),
		PeerIP:      contract.PeerIP(r.RemoteAddr),
		UpstreamKey: keys.UpstreamKey,
		Controls:    ctl,
		Body:        body,
	}, nil
}

func readBody(r *http.Request) ([]byte, error) {
	tooLarge := func() error {
		msg := fmt.Sprintf("request body is over the gateway limit of %d MB; the upstream was not asked", bodyLimit>>20)
		return &contract.Reject{Status: http.StatusRequestEntityTooLarge, Message: msg}
	}
	if r.ContentLength > bodyLimit {
		return nil, tooLarge()
	}
	if r.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	if int64(len(body)) > bodyLimit {
		return nil, tooLarge()
	}
	if err != nil {
		return nil, &contract.Reject{Status: http.StatusBadRequest, Message: "could not read the request body", Err: err}
	}
	return body, nil
}

func (ingress) Decode(_ context.Context, _ *contract.Envelope, body []byte) (contract.Decoded, error) {
	var q struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		return contract.Decoded{}, &contract.Reject{Status: http.StatusBadRequest, Message: "not a System One request", Err: err}
	}
	model := strings.TrimSpace(q.Model)
	if model == "" {
		return contract.Decoded{}, &contract.Reject{Status: http.StatusBadRequest, Message: `not a System One request: "model" is missing or empty`}
	}
	return contract.Decoded{IR: body, Model: model, Stream: false}, nil
}

func (ingress) Encode(_ context.Context, _ *contract.Call, ir any) ([]byte, error) {
	b, ok := ir.([]byte)
	if !ok {
		return nil, fmt.Errorf("%s: the IR is a %T, not the request body's []byte", ID, ir)
	}
	return bytes.Clone(b), nil
}

func write(w http.ResponseWriter, b []byte) error {
	if _, err := w.Write(b); err != nil {
		return fmt.Errorf("%s: write: %w", ID, err)
	}
	return nil
}

func (ingress) WriteResult(_ context.Context, w http.ResponseWriter, _ *contract.Call, res *contract.Result) error {
	if res == nil {
		return fmt.Errorf("%s: no result", ID)
	}
	if res.Protocol != Protocol || len(res.Raw) == 0 {
		return fmt.Errorf("%s: a result in protocol %q with %d raw bytes; this ingress writes only a raw body in its own protocol", ID, res.Protocol, len(res.Raw))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return write(w, res.Raw)
}

type nativeErrorDetail struct {
	ErrorType string `json:"error_type"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message"`
}

type nativeError struct {
	Detail nativeErrorDetail `json:"detail"`
}

const (
	typeInvalidRequest = "invalid_request_error"

	typeTimedOut = "request_timed_out"

	typeAPI = "api_error"
)

func errorType(o contract.Outcome) string {
	if o.Type != "" {
		return o.Type
	}
	if o.Kind == contract.OutcomeRefused && o.Code == codeModelNotFound {
		return typeInvalidRequest
	}
	status := o.StatusCode()
	switch o.Kind {
	case contract.OutcomeRefused:
		switch status {
		case http.StatusBadRequest:

			return typeInvalidRequest
		case http.StatusRequestEntityTooLarge:

			return typeInvalidRequest
		}
	case contract.OutcomeDeadline:
		return typeTimedOut
	case contract.OutcomeRequestRejected:

		switch status {
		case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
			return typeInvalidRequest
		}
	}

	return typeAPI
}

func retryAfter(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

func (ingress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	status := o.StatusCode()
	body := o.Raw
	if o.Protocol != Protocol || len(body) == 0 {
		code, fallback := reason.Of(o)
		msg := o.Message
		if strings.TrimSpace(msg) == "" {
			msg = fallback
			if msg == "" {
				msg = http.StatusText(status)
			}
		}
		var err error
		body, err = json.Marshal(nativeError{Detail: nativeErrorDetail{ErrorType: errorType(o), Code: code, Message: msg}})
		if err != nil {
			return fmt.Errorf("%s: encode the error body: %w", ID, err)
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if o.RetryAfter > 0 {
		h.Set("Retry-After", retryAfter(o.RetryAfter))
	}
	reason.SetRetryAdvice(h, o)
	w.WriteHeader(status)
	return write(w, body)
}
