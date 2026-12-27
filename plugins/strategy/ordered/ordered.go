package ordered

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "ordered"

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"strategy"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Strategy(ID, strategy{})
	if err != nil {
		return fmt.Errorf("%s: register strategy: %w", ID, err)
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

type strategy struct{}

var _ contract.Strategy = strategy{}

func (strategy) Order(_ context.Context, _ *contract.Call, cands []contract.Candidate) ([]int, error) {
	order := make([]int, len(cands))
	for i := range order {
		order[i] = i
	}
	return order, nil
}
