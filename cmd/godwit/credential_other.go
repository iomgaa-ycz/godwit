//go:build !linux && !darwin && !windows

package main

import (
	"errors"
	"os"
)

func credentialEcho(input *os.File) (func() error, error) {
	info, err := input.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return nil, errors.New("terminal credential input unavailable on this platform")
	}
	return nil, nil
}
