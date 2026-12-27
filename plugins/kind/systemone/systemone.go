package systemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	ID   = "systemone"
	Name = "systemone"
)

const (
	InputTokens  = "input_tokens"
	OutputTokens = "output_tokens"
)

const (
	defaultRetries      = 2
	defaultBackoffBase  = 500 * time.Millisecond
	defaultBackoffMax   = 5 * time.Second
	defaultRoundWaitMax = 30 * time.Second
	defaultDeadline     = 15 * time.Second

	defaultFirstEventTimeout = time.Duration(0)
	defaultEventGapTimeout   = time.Duration(0)
)

const bytesPerToken = 4

const service = "kind:" + Name

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"kind"}, Builtin: true, Provides: []string{service}, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Kind(Name, kind{})
	if err != nil {
		return fmt.Errorf("%s: register kind: %w", ID, err)
	}
	ctx.OnDispose(undo)
	if err := ctx.Provide(service, Name); err != nil {
		return fmt.Errorf("%s: provide %s: %w", ID, service, err)
	}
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

type kind struct{}

var _ contract.Kind = kind{}

func (kind) Capabilities() contract.Capabilities {
	return contract.Capabilities{Streamable: false}
}

func (kind) Measures() []contract.Measure {
	return []contract.Measure{
		{Name: InputTokens, Unit: contract.UnitToken, Role: contract.RoleInput},
		{Name: OutputTokens, Unit: contract.UnitToken},
	}
}

func (kind) Defaults() contract.GovernanceDefaults {
	return contract.GovernanceDefaults{
		Retries:           defaultRetries,
		FirstEventTimeout: defaultFirstEventTimeout,
		EventGapTimeout:   defaultEventGapTimeout,
		BackoffBase:       defaultBackoffBase,
		BackoffMax:        defaultBackoffMax,
		RoundWaitMax:      defaultRoundWaitMax,
		Deadline:          defaultDeadline,
	}
}

func (kind) Estimate(_ context.Context, call *contract.Call) (contract.Usage, error) {
	est := func(v int) contract.Quantity {
		return contract.Quantity{Value: float64(v), Source: contract.SourceEstimated}
	}
	return contract.Usage{
		InputTokens:  est(len(call.Body) / bytesPerToken),
		OutputTokens: est(0),
	}, nil
}
