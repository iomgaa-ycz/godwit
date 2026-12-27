//go:build !linux || !amd64

package main

import (
	"context"
	"errors"
	"sync/atomic"
)

type referenceProcess struct{ blocked atomic.Int64 }

func startReference(context.Context, string, string, []string, []string, map[uint16]bool) (*referenceProcess, error) {
	return nil, errors.New("reference capture requires Linux amd64 syscall tracing")
}
func (*referenceProcess) wait() error { return errors.New("reference tracing unavailable") }
func (*referenceProcess) stop() error { return errors.New("reference tracing unavailable") }
