//go:build windows

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

var cancelCredentialIO = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

func readCredentialInput(ctx context.Context, input *os.File, terminal bool) (raw []byte, err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("credential input cancelled: %w", err)
	}
	if err := cancelCredentialIO.Find(); err != nil {
		return nil, fmt.Errorf("find credential cancellation API: %w", err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var thread windows.Handle
	process := windows.CurrentProcess()
	if err := windows.DuplicateHandle(process, windows.CurrentThread(), process, &thread, windows.THREAD_TERMINATE, false, 0); err != nil {
		return nil, fmt.Errorf("open credential reader thread: %w", err)
	}
	handle := windows.Handle(input.Fd())
	finished, cancelled := make(chan struct{}), make(chan struct{})
	var cancelErr error
	stop := context.AfterFunc(ctx, func() {
		defer close(cancelled)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {

			if ok, _, callErr := cancelCredentialIO.Call(uintptr(thread)); ok == 0 && !errors.Is(callErr, windows.ERROR_NOT_FOUND) {
				cancelErr = fmt.Errorf("cancel synchronous credential input: %w", callErr)
			}
			if callErr := windows.CancelIoEx(handle, nil); callErr != nil && !errors.Is(callErr, windows.ERROR_NOT_FOUND) {
				cancelErr = errors.Join(cancelErr, fmt.Errorf("cancel overlapped credential input: %w", callErr))
			}
			select {
			case <-finished:
				return
			case <-ticker.C:
			}
		}
	})
	defer func() {
		close(finished)
		if !stop() {
			<-cancelled
		}
		if closeErr := windows.CloseHandle(thread); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close credential reader thread: %w", closeErr))
		}
		err = errors.Join(err, ctx.Err(), cancelErr)
	}()
	if terminal {
		raw, err = bufio.NewReader(input).ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			err = nil
		}
	} else {
		raw, err = io.ReadAll(input)
	}
	if err != nil {
		err = fmt.Errorf("read credential input: %w", err)
	}
	return raw, err
}
