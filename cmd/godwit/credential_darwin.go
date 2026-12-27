package main

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func credentialEcho(input *os.File) (func() error, error) {
	fd := int(input.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if errors.Is(err, unix.ENOTTY) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read terminal state: %w", err)
	}
	next := *old
	next.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &next); err != nil {
		return nil, fmt.Errorf("disable terminal echo: %w", err)
	}
	return func() error {
		if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, old); err != nil {
			return fmt.Errorf("restore terminal echo: %w", err)
		}
		return nil
	}, nil
}
