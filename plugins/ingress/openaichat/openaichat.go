package openaichat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/callerkeys"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	ID       = "openai-chat"
	Protocol = "openai-chat"
	Kind     = "chat"
	Path     = "/v1/chat/completions"
)

const bodyLimit = 512 << 20

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"ingress"}, Builtin: true, Requires: []string{"kind:" + Kind}, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Ingress(contract.Route{Method: http.MethodPost, Path: Path}, newIngress(bodyLimit))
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

type ingress struct {
	limit int64
}

var (
	_ contract.Ingress       = (*ingress)(nil)
	_ contract.StreamIngress = (*ingress)(nil)
)

func newIngress(limit int64) *ingress {
	return &ingress{limit: limit}
}

func (*ingress) Protocol() string { return Protocol }

func (in *ingress) Receive(_ context.Context, r *http.Request) (contract.Envelope, error) {
	ctl, err := contract.ParseControls(r.Header)
	if err != nil {
		return contract.Envelope{}, &contract.Reject{Status: http.StatusBadRequest, Message: err.Error(), Err: err}
	}
	keys, err := callerkeys.Parse(r)
	if err != nil {
		return contract.Envelope{}, err //nolint:wrapcheck
	}
	body, err := in.readBody(r)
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

func (in *ingress) readBody(r *http.Request) ([]byte, error) {
	tooLarge := func() error {
		msg := fmt.Sprintf("request body is over the gateway limit of %d MB; the upstream was not asked", in.limit>>20)
		return &contract.Reject{Status: http.StatusRequestEntityTooLarge, Message: msg}
	}
	if r.ContentLength > in.limit {
		return nil, tooLarge()
	}
	if r.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, in.limit+1))
	if int64(len(body)) > in.limit {
		return nil, tooLarge()
	}
	if err != nil {
		return nil, &contract.Reject{Status: http.StatusBadRequest, Message: "could not read the request body", Err: err}
	}
	return body, nil
}
