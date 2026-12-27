package online

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "online"

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"policy"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Policy(ID, policy{})
	if err != nil {
		return fmt.Errorf("%s: register policy: %w", ID, err)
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

const (
	maxRounds    contract.Limit = 3
	backoffBase                 = time.Second
	backoffMax                  = 2 * time.Second
	roundWaitMax                = 8 * time.Second

	stallWindow = 300 * time.Second
)

type policy struct{}

var _ contract.Policy = policy{}

func (policy) Table() (contract.PolicyTable, error) {
	budget, rounds := contract.Unlimited, maxRounds
	base, capWait := backoffBase, backoffMax
	wait := contract.WaitLimit(roundWaitMax)
	stall := stallWindow
	fallback, full := true, contract.FullEnd
	return contract.PolicyTable{
		RetryBudget:  &budget,
		MaxRounds:    &rounds,
		BackoffBase:  &base,
		BackoffMax:   &capWait,
		RoundWaitMax: &wait,
		StallWindow:  &stall,
		Fallback:     &fallback,
		OnFull:       &full,
		Pushback:     &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited},
		Unreached:    &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited},
		Transient:    &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited},
		SourceDead:   &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited},

		RequestRejected: &contract.FailureRule{Count: true, MaxFailures: contract.Unlimited},
	}, nil
}
