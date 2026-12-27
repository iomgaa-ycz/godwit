//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

func readCredentialInput(ctx context.Context, input *os.File, terminal bool) (raw []byte, err error) {
	fd := int(input.Fd())
	if fd < 0 || fd > math.MaxInt32 {
		return nil, errors.New("input descriptor out of range")
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		return nil, fmt.Errorf("read input flags: %w", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("set input flags: %w", err)
	}
	defer func() {
		if _, restoreErr := unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore input flags: %w", restoreErr))
		}
	}()
	buffer := make([]byte, 4096)
	if terminal {
		buffer = buffer[:1]
	}
	defer clear(buffer)
	for {
		if err := ctx.Err(); err != nil {
			return raw, fmt.Errorf("credential input cancelled: %w", err)
		}
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		_, err := unix.Poll(poll, 50)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return raw, fmt.Errorf("poll credential input: %w", err)
		}
		if poll[0].Revents == 0 {
			continue
		}
		n, err := unix.Read(fd, buffer)
		raw = append(raw, buffer[:max(n, 0)]...)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return raw, fmt.Errorf("read credential input: %w", err)
		}
		if n == 0 || terminal && buffer[n-1] == '\n' {
			if err := ctx.Err(); err != nil {
				return raw, fmt.Errorf("credential input cancelled: %w", err)
			}
			return raw, nil
		}
	}
}
