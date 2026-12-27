package main

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func credentialEcho(input *os.File) (func() error, error) {
	handle := windows.Handle(input.Fd())
	var mode uint32
	err := windows.GetConsoleMode(handle, &mode)
	if errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read console mode: %w", err)
	}
	if err := windows.SetConsoleMode(handle, mode&^windows.ENABLE_ECHO_INPUT); err != nil {
		return nil, fmt.Errorf("disable console echo: %w", err)
	}
	return func() error {
		if err := windows.SetConsoleMode(handle, mode); err != nil {
			return fmt.Errorf("restore console echo: %w", err)
		}
		return nil
	}, nil
}
