//go:build linux && amd64

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type referenceProcess struct {
	cancel  context.CancelFunc
	done    chan error
	blocked atomic.Int64
}

func startReference(ctx context.Context, binary, dir string, env, args []string, ports map[uint16]bool) (*referenceProcess, error) {
	ctx, cancel := context.WithCancel(ctx)
	p := &referenceProcess{cancel: cancel, done: make(chan error, 1)}
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		p.done <- p.run(ctx, binary, dir, env, args, ports, started)
	}()
	if err := <-started; err != nil {
		cancel()
		return nil, err
	}
	return p, nil
}

func (p *referenceProcess) run(ctx context.Context, binary, dir string, env, args []string, ports map[uint16]bool, started chan<- error) (err error) {
	announced := false
	defer func() {
		if !announced {
			started <- err
		}
	}()
	process, err := os.StartProcess(binary, append([]string{binary}, args...), &os.ProcAttr{Dir: dir, Env: env, Files: []*os.File{os.Stdin, os.Stderr, os.Stderr}, Sys: &syscall.SysProcAttr{Ptrace: true, Setpgid: true}})
	if err != nil {
		return fmt.Errorf("start traced reference: %w", err)
	}
	pid := process.Pid
	finished := make(chan struct{})
	defer func() {
		close(finished)
		if killErr := syscall.Kill(-pid, syscall.SIGKILL); killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			err = errors.Join(err, fmt.Errorf("kill reference group: %w", killErr))
		}

		for {
			var status syscall.WaitStatus
			tid, waitErr := syscall.Wait4(-pid, &status, syscall.WALL, nil)
			if errors.Is(waitErr, syscall.EINTR) {
				continue
			}
			if errors.Is(waitErr, syscall.ECHILD) {
				break
			}
			if waitErr != nil {
				err = errors.Join(err, fmt.Errorf("reap reference: %w", waitErr))
				break
			}
			if status.Stopped() {
				if resumeErr := syscall.PtraceCont(tid, int(syscall.SIGKILL)); resumeErr != nil && !errors.Is(resumeErr, syscall.ESRCH) {
					err = errors.Join(err, fmt.Errorf("terminate traced thread: %w", resumeErr))
				}
			}
		}
		err = errors.Join(err, process.Release())
	}()
	var status syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
		return fmt.Errorf("wait for trace stop: %w", err)
	}
	if !status.Stopped() {
		return errors.New("reference did not enter trace stop")
	}
	const options = syscall.PTRACE_O_TRACESYSGOOD | syscall.PTRACE_O_TRACECLONE | syscall.PTRACE_O_TRACEFORK | syscall.PTRACE_O_TRACEVFORK | syscall.PTRACE_O_TRACEEXEC | 0x100000
	if err := syscall.PtraceSetOptions(pid, options); err != nil {
		return fmt.Errorf("install reference trace options: %w", err)
	}
	if err := syscall.PtraceSyscall(pid, 0); err != nil {
		return fmt.Errorf("continue reference: %w", err)
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		case <-finished:
		}
	}()
	announced = true
	started <- nil
	err = p.trace(ctx, pid, ports)
	if ctx.Err() != nil && errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("reference stopped: %w", ctx.Err())
	}
	return err
}

func (p *referenceProcess) wait() error {
	defer p.cancel()
	return <-p.done
}

func (p *referenceProcess) stop() error {
	p.cancel()
	err := <-p.done
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (p *referenceProcess) trace(ctx context.Context, group int, ports map[uint16]bool) error {
	denied := map[int]bool{}
	alive := map[int]bool{group: true}
	var mainStatus syscall.WaitStatus
	for len(alive) > 0 {
		var status syscall.WaitStatus
		tid, err := syscall.Wait4(-group, &status, syscall.WALL, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return fmt.Errorf("wait for reference syscall: %w", err)
		}
		if status.Exited() || status.Signaled() {
			delete(alive, tid)
			delete(denied, tid)
			if tid == group {
				mainStatus = status
			}
			continue
		}
		alive[tid] = true
		signal := 0
		switch {
		case status.StopSignal() == syscall.SIGTRAP|0x80:
			entry, err := syscallEntry(tid)
			if errors.Is(err, syscall.ESRCH) {
				continue
			}
			if err != nil {
				return err
			}
			var regs syscall.PtraceRegs
			if err := syscall.PtraceGetRegs(tid, &regs); err != nil {
				if errors.Is(err, syscall.ESRCH) {
					continue
				}
				return fmt.Errorf("read reference registers: %w", err)
			}
			if entry {
				block, err := denyReferenceSyscall(tid, &regs, ports)
				if errors.Is(err, syscall.ESRCH) {
					continue
				}
				if err != nil {
					return err
				}
				denied[tid] = block
				if block {
					regs.Orig_rax = ^uint64(0)
					p.blocked.Add(1)
				}
			} else if denied[tid] {
				regs.Rax = ^uint64(syscall.EACCES - 1)
				denied[tid] = false
			}
			if err := syscall.PtraceSetRegs(tid, &regs); err != nil {
				if errors.Is(err, syscall.ESRCH) {
					continue
				}
				return fmt.Errorf("write reference registers: %w", err)
			}
		case status.StopSignal() == syscall.SIGTRAP && status.TrapCause() != 0:
			if status.TrapCause() != syscall.PTRACE_EVENT_EXEC {
				child, err := syscall.PtraceGetEventMsg(tid)
				if errors.Is(err, syscall.ESRCH) {
					continue
				}
				if err != nil {
					return fmt.Errorf("read traced child: %w", err)
				}
				alive[int(child)] = true
			}
		case status.StopSignal() == syscall.SIGSTOP:

		default:
			signal = int(status.StopSignal())
		}
		if err := syscall.PtraceSyscall(tid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("continue traced thread: %w", err)
		}
	}
	if mainStatus.Signaled() && mainStatus.Signal() == syscall.SIGKILL && ctx.Err() != nil {
		return fmt.Errorf("reference stopped: %w", ctx.Err())
	}
	if mainStatus.Exited() && mainStatus.ExitStatus() == 0 {
		return nil
	}
	return fmt.Errorf("reference exited with status %d", mainStatus)
}

func syscallEntry(tid int) (bool, error) {
	var info [88]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_PTRACE, 0x420e, uintptr(tid), uintptr(len(info)), uintptr(unsafe.Pointer(&info[0])), 0, 0) //nolint:gosec
	if errno != 0 {
		return false, fmt.Errorf("read reference syscall info: %w", errno)
	}
	if binary.LittleEndian.Uint32(info[4:8]) != 0xc000003e || info[0] != 1 && info[0] != 2 {
		return false, errors.New("unsupported reference syscall ABI or stop")
	}
	return info[0] == 1, nil
}

func denyReferenceSyscall(tid int, r *syscall.PtraceRegs, ports map[uint16]bool) (bool, error) {
	if r.Orig_rax >= 0x40000000 {
		return true, errors.New("unsupported reference syscall number")
	}
	switch r.Orig_rax {
	case syscall.SYS_SOCKET:

		return r.Rdi != syscall.AF_INET && r.Rdi != syscall.AF_INET6 || r.Rsi&0xf != syscall.SOCK_STREAM, nil
	case syscall.SYS_CONNECT:
		if r.Rdx < 16 || r.Rdx > 128 {
			return true, nil
		}
		address := make([]byte, int(r.Rdx))
		n, err := syscall.PtracePeekData(tid, uintptr(r.Rsi), address)
		if err != nil {
			return true, fmt.Errorf("inspect reference connect: %w", err)
		}
		if n != len(address) {
			return true, errors.New("short reference connect address")
		}
		family := binary.LittleEndian.Uint16(address[:2])
		port := binary.BigEndian.Uint16(address[2:4])
		if !ports[port] {
			return true, nil
		}
		switch family {
		case syscall.AF_INET:
			return !net.IP(address[4:8]).Equal(net.IPv4(127, 0, 0, 1)), nil
		case syscall.AF_INET6:
			return len(address) < 28 || !net.IP(address[8:24]).Equal(net.IPv6loopback), nil
		default:
			return true, nil
		}
	case syscall.SYS_SETPGID, syscall.SYS_SETSID:
		return true, nil
	case syscall.SYS_SENDTO, syscall.SYS_SENDMSG, 307:
		return true, nil
	}
	return false, nil
}
