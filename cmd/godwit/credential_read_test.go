package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

type credentialReadContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (ctx *credentialReadContext) Err() error {
	err := ctx.Context.Err()
	ctx.once.Do(func() { close(ctx.entered) })
	if err != nil {
		return fmt.Errorf("credential context: %w", err)
	}
	return nil
}

func checkCredentialReadCancellation(t *testing.T, input, writer *os.File, terminal bool) {
	t.Helper()
	defer func() {
		if err := input.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
		if err := writer.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
	}()
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &credentialReadContext{Context: base, entered: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		raw, err := readCredentialInput(ctx, input, terminal)
		clear(raw)
		done <- err
	}()
	<-ctx.entered

	select {
	case err := <-done:
		t.Fatal("credential read ended without input or cancellation", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("credential read did not return context cancellation", err)
		}
	case <-time.After(time.Second):
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
		err := <-done
		t.Fatal("credential read ignored cancellation after starting", err)
	}
}

func TestCredentialReadCancellationAfterStarting(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			input, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			checkCredentialReadCancellation(t, input, writer, terminal)
		})
	}
}
