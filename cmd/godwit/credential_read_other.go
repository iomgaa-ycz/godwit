//go:build !aix && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris && !windows

package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
)

func readCredentialInput(ctx context.Context, input *os.File, terminal bool) (raw []byte, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cancelled := make(chan struct{})
	var closeErr error
	stop := context.AfterFunc(ctx, func() {
		defer close(cancelled)
		closeErr = input.Close()
	})
	defer func() {
		if !stop() {
			<-cancelled
		}
		err = errors.Join(err, ctx.Err(), closeErr)
	}()
	if !terminal {
		return io.ReadAll(input)
	}
	raw, err = bufio.NewReader(input).ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return raw, err
}
