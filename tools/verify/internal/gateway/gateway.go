package gateway

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

type Account struct {
	ID             string   `json:"id"`
	Adapter        string   `json:"adapter"`
	Models         []string `json:"models"`
	MaxConcurrency int      `json:"max_concurrency,omitempty"`
	MaxRPM         int      `json:"max_rpm,omitempty"`
	Weight         int      `json:"weight,omitempty"`
	Priority       int      `json:"priority,omitempty"`
	Credential     string   `json:"-"`
	BaseURL        string   `json:"-"`
}

type Project struct {
	Name           string   `json:"name"`
	Policy         string   `json:"policy,omitempty"`
	Deadline       string   `json:"deadline,omitempty"`
	MaxConcurrency int      `json:"max_concurrency,omitempty"`
	QueueLimit     int      `json:"queue_limit,omitempty"`
	QueueWait      int      `json:"queue_wait,omitempty"`
	Accounts       []string `json:"accounts,omitempty"`
}

type Policy struct {
	Name  string `json:"name"`
	Base  string `json:"base"`
	Stall string `json:"stall,omitempty"`
}

type Model struct {
	Name     string `json:"name"`
	Strategy string `json:"strategy,omitempty"`
	Affinity string `json:"affinity,omitempty"`
	Policy   string `json:"policy,omitempty"`
}

const (
	DataDir    = "data"
	ConfigPath = "data/config.yaml"
	taskset    = "/usr/bin/taskset"
)

type Config struct {
	Listen       string
	ShutdownWait string
	CallerKey    string
	Projects     []Project
	Policies     []Policy
	Models       []Model
	Accounts     []Account
}

func q(s string) string { return strconv.Quote(s) }

func list(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = q(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func Write(root *os.Root, c Config) error {
	codex := slices.ContainsFunc(c.Accounts, func(a Account) bool { return a.Adapter == "codex" })
	dirs := []string{"accounts", "state", "ledger"}
	if codex {
		dirs = append(dirs, "codex")
	}
	for _, d := range dirs {
		if err := root.MkdirAll(DataDir+"/"+d, 0o700); err != nil {
			return fmt.Errorf("make data dir: %w", err)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "listen: %s\ndata_dir: %s\nproxy: \"\"\nexpose_account_header: true\nshutdown_wait: %s\nrecords:\n  detail_limit: 96\n", q(c.Listen), q(DataDir), q(c.ShutdownWait))
	b.WriteString("plugins:\n  - id: openai-chat\n  - id: anthropic-messages\n")
	if codex {
		b.WriteString("  - id: openai-responses\n")
	}
	b.WriteString("  - id: static-keys\n    config:\n      keys:\n")
	var names []string
	for _, p := range c.Projects {
		names = append(names, p.Name)
	}
	fmt.Fprintf(&b, "        - id: \"verify\"\n          key: %s\n", q(c.CallerKey))
	if len(names) > 0 {
		fmt.Fprintf(&b, "          projects: %s\n", list(names))
	}
	b.WriteString("  - id: chat\n  - id: openai-compat\n  - id: anthropic\n  - id: chat-anthropic\n  - id: smart\n  - id: weighted\n  - id: ordered\n  - id: experiment\n  - id: online\n")
	if codex {
		fmt.Fprintf(&b, "  - id: codex\n    config:\n      dir: %s\n", q(DataDir+"/codex"))
	}
	fmt.Fprintf(&b, "  - id: file\n    config:\n      dir: %s\n", q(DataDir+"/state"))
	fmt.Fprintf(&b, "  - id: ledger\n    config:\n      dir: %s\n", q(DataDir+"/ledger"))
	if len(c.Models) > 0 {
		b.WriteString("models:\n")
		for _, m := range c.Models {
			fmt.Fprintf(&b, "  %s:\n", q(m.Name))
			if m.Strategy != "" {
				fmt.Fprintf(&b, "    strategy: %s\n", m.Strategy)
			}
			if m.Affinity != "" {
				fmt.Fprintf(&b, "    affinity: %s\n", m.Affinity)
			}
			if m.Policy != "" {
				fmt.Fprintf(&b, "    policy: %s\n", q(m.Policy))
			}
		}
	}
	if len(c.Policies) > 0 {
		b.WriteString("policies:\n")
		for _, p := range c.Policies {
			fmt.Fprintf(&b, "  %s:\n    base: %s\n", q(p.Name), q(p.Base))
			if p.Stall != "" {
				fmt.Fprintf(&b, "    stall: %s\n", p.Stall)
			}
		}
	}
	var set []Project
	for _, p := range c.Projects {
		if p.Policy != "" || p.Deadline != "" || p.MaxConcurrency > 0 || len(p.Accounts) > 0 {
			set = append(set, p)
		}
	}
	if len(set) > 0 {
		b.WriteString("projects:\n")
		for _, p := range set {
			fmt.Fprintf(&b, "  %s:\n", q(p.Name))
			if p.Policy != "" {
				fmt.Fprintf(&b, "    policy: %s\n", q(p.Policy))
			}
			if p.Deadline != "" {
				fmt.Fprintf(&b, "    deadline: %s\n", p.Deadline)
			}
			if p.MaxConcurrency > 0 {
				fmt.Fprintf(&b, "    max_concurrency: %d\n", p.MaxConcurrency)
			}
			if p.QueueLimit > 0 {
				fmt.Fprintf(&b, "    queue_limit: %d\n", p.QueueLimit)
			}
			if p.QueueWait > 0 {
				fmt.Fprintf(&b, "    queue_wait: %d\n", p.QueueWait)
			}
			if len(p.Accounts) > 0 {
				fmt.Fprintf(&b, "    accounts: %s\n", list(p.Accounts))
			}
		}
	}
	for _, a := range c.Accounts {
		if err := writeAccount(root, a); err != nil {
			return err
		}
	}
	if err := root.WriteFile(ConfigPath, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func codexSeed(root *os.Root, a Account) (string, error) {
	seed, err := json.Marshal(map[string]any{
		"auth_mode":    "chatgpt",
		"tokens":       map[string]any{"id_token": "fake-id-" + a.ID, "access_token": a.Credential, "refresh_token": "fake-refresh-" + a.ID, "account_id": "fake-account-" + a.ID},
		"last_refresh": time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return "", fmt.Errorf("encode codex seed %s: %w", a.ID, err)
	}
	sum := sha256.Sum256(seed)
	if err := root.WriteFile(DataDir+"/codex/"+hex.EncodeToString(sum[:])+".token", seed, 0o600); err != nil {
		return "", fmt.Errorf("write codex token %s: %w", a.ID, err)
	}
	return string(seed), nil
}

func writeAccount(root *os.Root, a Account) error {
	settings := map[string]any{"base_url": a.BaseURL}
	credential := a.Credential
	switch a.Adapter {
	case "anthropic":
		settings["auth_header"] = "x-api-key"
	case "codex":
		seed, err := codexSeed(root, a)
		if err != nil {
			return err
		}
		credential = seed
	}
	body := map[string]any{"adapter": a.Adapter, "models": a.Models, "credential": credential, "settings": settings}
	if a.MaxConcurrency > 0 {
		body["max_concurrency"] = a.MaxConcurrency
	}
	if a.MaxRPM > 0 {
		body["max_rpm"] = a.MaxRPM
	}
	if a.Weight > 0 {
		body["weight"] = a.Weight
	}
	if a.Priority != 0 {
		body["priority"] = a.Priority
	}
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode account %s: %w", a.ID, err)
	}
	if err := root.WriteFile(DataDir+"/accounts/"+a.ID+".json", b, 0o600); err != nil {
		return fmt.Errorf("write account %s: %w", a.ID, err)
	}
	return nil
}

func FreePort() (string, error) {
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("find a free port: %w", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		return "", fmt.Errorf("release the free port: %w", err)
	}
	return addr, nil
}

func Env(runDir string, extra ...string) []string {
	return append([]string{"PATH=/usr/bin:/bin", "HOME=" + runDir, "TZ=UTC"}, extra...)
}

func Version(abs, runDir string) (string, error) {
	probe := &exec.Cmd{Path: abs, Args: []string{abs, "version"}, Dir: runDir, Env: Env(runDir)}
	out, err := probe.Output()
	if err != nil {
		return "", fmt.Errorf("gateway version: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

type Process struct {
	cmd  *exec.Cmd
	pid  int
	done chan struct{}
	err  error
	log  string
}

func Launch(abs, runDir, logPath, cpus, proxy string) (*Process, error) {
	args := []string{abs, "serve", "-config", ConfigPath}
	path := abs
	if cpus != "" {
		path, args = taskset, append([]string{taskset, "-c", cpus}, args...)
	}
	cmd := &exec.Cmd{Path: path, Args: args, Dir: runDir, Env: Env(runDir, "HTTP_PROXY="+proxy, "HTTPS_PROXY="+proxy, "NO_PROXY=127.0.0.1,localhost")}
	f, err := os.OpenFile(filepath.Clean(logPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create gateway log: %w", err)
	}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("start gateway: %w", err)
	}
	p := &Process{cmd: cmd, pid: cmd.Process.Pid, done: make(chan struct{}), log: logPath}
	go func() {
		p.err = errors.Join(cmd.Wait(), f.Close())
		close(p.done)
	}()
	return p, nil
}

func (p *Process) PID() int { return p.pid }

func (p *Process) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *Process) WaitReady(addr string, timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		select {
		case <-p.done:
			tail, _ := os.ReadFile(filepath.Clean(p.log))
			return fmt.Errorf("gateway exited before it listened: %w; log: %s", p.exitErr(), lastLines(string(tail), 8))
		default:
		}
		c, err := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(context.Background(), "tcp", addr)
		if err == nil {
			_ = c.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("gateway did not listen in time")
}

func (p *Process) exitErr() error {
	if p.err != nil {
		return p.err
	}
	return errors.New("exit status 0")
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

type Stopped struct {
	Drain  time.Duration
	Exit   int
	Killed bool
}

func (p *Process) Stop(timeout time.Duration) (Stopped, error) {
	begin := time.Now()
	if p.Exited() {
		return Stopped{Exit: p.exitCode()}, fmt.Errorf("gateway exited before it was stopped: %w", p.exitErr())
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return p.kill(begin), fmt.Errorf("signal gateway: %w", err)
	}
	select {
	case <-p.done:
	case <-time.After(timeout):
		return p.kill(begin), nil
	}
	st := Stopped{Drain: time.Since(begin), Exit: p.exitCode()}
	var exit *exec.ExitError
	if p.err != nil && !errors.As(p.err, &exit) {
		return st, fmt.Errorf("wait for gateway: %w", p.err)
	}
	return st, nil
}

func (p *Process) kill(begin time.Time) Stopped {
	_ = p.cmd.Process.Kill()
	<-p.done
	return Stopped{Drain: time.Since(begin), Exit: -1, Killed: true}
}

func (p *Process) Reap() {
	if p.Exited() {
		return
	}
	_ = p.cmd.Process.Kill()
	<-p.done
}

func (p *Process) exitCode() int {
	var exit *exec.ExitError
	if errors.As(p.err, &exit) {
		return exit.ExitCode()
	}
	if p.err != nil {
		return -1
	}
	return 0
}

func (p *Process) Sample(ctx context.Context, clock *record.Clock, every time.Duration, out *record.Writer) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if s, ok := readProc(p.pid, clock); ok {
			out.Put(s)
		}
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			return
		case <-t.C:
		}
	}
}

func readProc(pid int, clock *record.Clock) (record.Sample, bool) {
	s := record.Sample{TNS: clock.Since()}
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return s, false
	}
	sc := bufio.NewScanner(strings.NewReader(string(status)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "VmRSS:":
			s.RSSKiB = v
		case "VmHWM:":
			s.HWMKiB = v
		case "Threads:":
			s.Threads = int(v)
		}
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err == nil {
		if i := strings.LastIndexByte(string(stat), ')'); i > 0 {
			f := strings.Fields(string(stat)[i+1:])
			if len(f) > 12 {
				s.UTimeTicks, _ = strconv.ParseInt(f[11], 10, 64)
				s.STimeTicks, _ = strconv.ParseInt(f[12], 10, 64)
			}
		}
	}
	if fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil {
		s.FDs = len(fds)
	}
	return s, true
}

type Sinkhole struct {
	l     net.Listener
	clock *record.Clock
	out   *record.Writer
	wg    sync.WaitGroup
}

func OpenSinkhole(clock *record.Clock, out *record.Writer) (*Sinkhole, error) {
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("open outbound sinkhole: %w", err)
	}
	s := &Sinkhole{l: l, clock: clock, out: out}
	s.wg.Add(1)
	go s.serve()
	return s, nil
}

func (s *Sinkhole) URL() string { return "http://" + s.l.Addr().String() }

const (
	Refused            = "refused"
	RefusedUnconfirmed = "refused_unconfirmed"
	ListenerError      = "listener_error"
)

func (s *Sinkhole) serve() {
	defer s.wg.Done()
	for {
		c, err := s.l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			s.out.Put(record.Outbound{TNS: s.clock.Since(), BeforeLoad: !s.clock.Loaded(), Method: "(listener)", Disposition: ListenerError})
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			first, _ := bufio.NewReader(c).ReadString('\n')
			at, before := s.clock.Since(), !s.clock.Loaded()
			method, dest := Sanitize(first)
			_, werr := c.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			disposition := Refused
			if err := errors.Join(werr, c.Close()); err != nil {
				disposition = RefusedUnconfirmed
			}
			s.out.Put(record.Outbound{TNS: at, BeforeLoad: before, Method: method, Destination: dest, Disposition: disposition})
		}()
	}
}

func validHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	return h != "" && len(h) <= 253 && strings.Trim(h, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") == ""
}

func authority(a string) (string, bool) {
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return a, !strings.ContainsAny(a, ":[]") && validHost(a)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port || !validHost(host) {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

func Sanitize(first string) (method, dest string) {
	f := strings.Fields(first)
	if len(f) == 0 {
		return "", ""
	}
	method = f[0]
	if len(method) > 16 || strings.Trim(method, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return "(unparsed)", ""
	}
	if len(f) < 2 {
		return method, ""
	}
	target := f[1]
	if method == "CONNECT" {
		if a, ok := authority(target); ok && strings.Contains(a, ":") {
			return method, a
		}
		return method, "(malformed)"
	}
	if i := strings.Index(target, "://"); i >= 0 {
		scheme, rest := target[:i], target[i+3:]
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			rest = rest[:j]
		}
		if k := strings.LastIndexByte(rest, '@'); k >= 0 {
			rest = rest[k+1:]
		}
		if a, ok := authority(rest); ok && (scheme == "http" || scheme == "https") {
			return method, scheme + "://" + a
		}
		return method, "(malformed)"
	}
	return method, "(relative)"
}

func (s *Sinkhole) Close() error {
	err := s.l.Close()
	s.wg.Wait()
	if err != nil {
		return fmt.Errorf("close outbound sinkhole: %w", err)
	}
	return nil
}
