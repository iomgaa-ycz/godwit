package admin

import (
	"context"
	"errors"
)

func (h *Handler) setPriceOverride(context.Context, *teamCall) (any, error) {
	return nil, errors.ErrUnsupported
}

func (h *Handler) deletePriceOverride(context.Context, *teamCall) (any, error) {
	return nil, errors.ErrUnsupported
}
