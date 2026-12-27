package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/gateway"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/load"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/report"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/scenario"
)

const callerKey = "verify-caller-key"

var readyTimeout = 30 * time.Second

func isolated() (string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return "", fmt.Errorf("list network interfaces: %w", err)
	}
	return isolation(ifs)
}

func isolation(ifs []net.Interface) (string, error) {
	up := false
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback == 0 {
			return "", fmt.Errorf("network isolation unavailable: interface %s is not loopback; run inside a network namespace with only loopback, for example: unshare -rn sh -c 'ip link set lo up && exec godwit-verify run ...'", i.Name)
		}
		up = up || i.Flags&net.FlagUp != 0
	}
	if !up {
		return "", errors.New("network isolation: loopback is down; bring it up inside the namespace (ip link set lo up)")
	}
	return check.IsolationVerified, nil
}

func resolve(bin string) (string, error) {
	abs, err := filepath.Abs(bin)
	if err != nil {
		return "", fmt.Errorf("resolve binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return abs, nil
}

func fresh(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	if _, err := os.Stat(abs); err == nil {
		return "", fmt.Errorf("%s exists; choose a new directory", path)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("make %s: %w", path, err)
	}
	return abs, nil
}

func writeNew(root *os.Root, name string, b []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	_, werr := f.Write(b)
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func clockTicks(runDir string) (int, error) {
	probe := &exec.Cmd{Path: "/usr/bin/getconf", Args: []string{"/usr/bin/getconf", "CLK_TCK"}, Dir: runDir, Env: gateway.Env(runDir)}
	out, err := probe.Output()
	if err != nil {
		return 0, fmt.Errorf("read the clock tick rate: %w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("read the clock tick rate: %q", out)
	}
	return n, nil
}

func describe(sc scenario.Scenario, abs, label, cpus, runDir string) (report.Meta, error) {
	f, err := os.OpenInRoot(filepath.Dir(abs), filepath.Base(abs))
	if err != nil {
		return report.Meta{}, fmt.Errorf("open binary: %w", err)
	}
	h := sha256.New()
	_, herr := io.Copy(h, f)
	if err := errors.Join(herr, f.Close()); err != nil {
		return report.Meta{}, fmt.Errorf("hash binary: %w", err)
	}
	version, err := gateway.Version(abs, runDir)
	if err != nil {
		return report.Meta{}, fmt.Errorf("describe the binary: %w", err)
	}
	ticks, err := clockTicks(runDir)
	if err != nil {
		return report.Meta{}, err
	}
	id := make([]byte, 4)
	if _, err := rand.Read(id); err != nil {
		return report.Meta{}, fmt.Errorf("make a run id: %w", err)
	}
	cpu, cores, mem, kernel := report.Hardware()
	return report.Meta{
		RunID: hex.EncodeToString(id), Scene: sc.Name, Title: sc.Title, Ingress: sc.Ingress, Label: label, Binary: filepath.Base(abs), BinarySHA256: hex.EncodeToString(h.Sum(nil)),
		Version: version, Harness: runtime.Version(), CheckerVersion: check.Version, CPU: cpu, Cores: cores, MemKiB: mem, Kernel: kernel,
		GatewayCPUs: cpus, Seed: sc.Seed, PlannedLoad: sc.Duration, ClockTicks: ticks,
	}, nil
}

type writers struct {
	up, client, intents, samples, events, outbound *record.Writer
}

func openWriters(root *os.Root) (writers, error) {
	var w writers
	for _, x := range []struct {
		p    **record.Writer
		name string
	}{{&w.up, "upstream.jsonl"}, {&w.client, "client.jsonl"}, {&w.intents, "intents.jsonl"}, {&w.samples, "samples.jsonl"}, {&w.events, "events.jsonl"}, {&w.outbound, "outbound.jsonl"}} {
		var err error
		if *x.p, err = record.Create(root, x.name); err != nil {
			return w, errors.Join(err, w.close())
		}
	}
	return w, nil
}

func (w writers) all() []*record.Writer {
	return []*record.Writer{w.up, w.client, w.intents, w.samples, w.events, w.outbound}
}

func (w writers) close() error {
	var errs []error
	for _, x := range w.all() {
		if x != nil {
			errs = append(errs, x.Close())
		}
	}
	return errors.Join(errs...)
}

func (w writers) late() error {
	for _, x := range w.all() {
		if x != nil && x.Late() > 0 {
			return fmt.Errorf("%d record(s) arrived after their file was closed", x.Late())
		}
	}
	return nil
}

type tracker struct {
	mu      sync.Mutex
	cond    *sync.Cond
	active  int
	closing bool
}

func newTracker() *tracker {
	t := &tracker{}
	t.cond = sync.NewCond(&t.mu)
	return t
}

func (t *tracker) enter() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closing {
		return false
	}
	t.active++
	return true
}

func (t *tracker) leave() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	t.cond.Broadcast()
}

func (t *tracker) drain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closing = true
	for t.active > 0 {
		t.cond.Wait()
	}
}

func execute(sc scenario.Scenario, dir string, root *os.Root, bin, cpus, private string, meta *report.Meta) (err error) {
	clock := record.NewClock(time.Now())
	ws, err := openWriters(root)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, ws.close())
		if err == nil {
			err = ws.late()
		}
	}()
	fake := fakeup.New(clock, sc.Seed, ws.up, sc.Upstream)
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for the fake upstream: %w", err)
	}
	handlers := newTracker()
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !handlers.enter() {
			http.Error(w, "closing", http.StatusServiceUnavailable)
			return
		}
		defer handlers.leave()
		fake.ServeHTTP(w, r)
	})}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	defer func() {
		cerr := srv.Close()
		handlers.drain()
		if serr := <-served; serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			cerr = errors.Join(cerr, fmt.Errorf("fake upstream: %w", serr))
		}
		err = errors.Join(err, cerr)
	}()
	base := "http://" + ln.Addr().String()
	accts := make([]gateway.Account, len(sc.Accounts))
	for i, a := range sc.Accounts {
		a.Credential = "fake-" + a.ID
		a.BaseURL = base
		switch a.Adapter {
		case "openai-compat":
			a.BaseURL = base + "/v1"
		case "codex":
			a.BaseURL = base + "/backend"
		}
		fake.Register(a.ID, a.Credential, a.Models...)
		accts[i] = a
	}
	sink, err := gateway.OpenSinkhole(clock, ws.outbound)
	if err != nil {
		return fmt.Errorf("start the run: %w", err)
	}
	defer func() { err = errors.Join(err, sink.Close()) }()
	listen, err := gateway.FreePort()
	if err != nil {
		return fmt.Errorf("start the run: %w", err)
	}
	if err := gateway.Write(root, gateway.Config{Listen: listen, ShutdownWait: sc.ShutdownWait, CallerKey: callerKey, Projects: sc.Projects, Policies: sc.Policies, Models: sc.Models, Accounts: accts}); err != nil {
		return fmt.Errorf("configure the gateway: %w", err)
	}
	meta.ProcessStarted = time.Now()
	proc, err := gateway.Launch(bin, dir, filepath.Join(private, "godwit.raw.log"), cpus, sink.URL())
	if err != nil {
		return fmt.Errorf("launch the gateway: %w", err)
	}
	defer proc.Reap()
	if err := proc.WaitReady(listen, readyTimeout); err != nil {
		return fmt.Errorf("wait for the gateway: %w", err)
	}
	meta.Ready = time.Now()
	limit, err := time.ParseDuration(sc.ShutdownWait)
	if err != nil {
		return fmt.Errorf("shutdown wait: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), sc.Duration+20*time.Minute)
	defer cancel()
	var later []scenario.Step
	loadStart := time.Now()
	clock.Start(loadStart)
	meta.Started = loadStart
	for _, s := range sc.Steps {
		if s.At <= 0 {
			apply(s, fake, clock, ws.events)
		} else {
			later = append(later, s)
		}
	}
	var bg sync.WaitGroup
	sampleCtx, stopSampling := context.WithCancel(ctx)
	defer func() {
		stopSampling()
		cancel()
		bg.Wait()
	}()
	bg.Go(func() { proc.Sample(sampleCtx, clock, time.Second, ws.samples) })
	bg.Go(func() { timeline(ctx, later, fake, clock, ws.events) })
	runner := load.New("http://"+listen, callerKey, meta.RunID, clock, ws.client, ws.intents, sc.Seed, 4096)
	done := make(chan struct{})
	bg.Go(func() {
		runner.Run(ctx, sc.Jobs)
		close(done)
	})
	cutoff := make(chan int64, 1)
	bg.Go(func() {
		wait(ctx, loadStart.Add(sc.Duration))
		cutoff <- clock.Since()
	})
	stop := check.Shutdown{Limit: limit}
	var stopErr error
	var st gateway.Stopped
	if sc.StopUnderLoad {
		meta.CutoffNS = <-cutoff
		wait(ctx, loadStart.Add(sc.Duration+200*time.Millisecond))
		stop.Requested, stop.SignalNS = true, clock.Since()
		ws.events.Put(record.Event{TNS: stop.SignalNS, Kind: "stop", Detail: "SIGTERM to the gateway while calls are in flight"})
		st, stopErr = proc.Stop(limit + 45*time.Second)
		<-done
	} else {
		<-done
		meta.CutoffNS = <-cutoff
		time.Sleep(time.Second)
		stop.SignalNS = clock.Since()
		st, stopErr = proc.Stop(limit + 45*time.Second)
	}
	meta.ActualLoad = time.Duration(meta.CutoffNS)
	meta.LastCompletion = runner.LastEnd()
	meta.ExitNS = stop.SignalNS + int64(st.Drain)
	stop.Drain, stop.Exit, stop.Killed = st.Drain, st.Exit, st.Killed
	if stopErr != nil {
		stop.SignalErr = stopErr.Error()
	}
	stopSampling()
	if err := record.WriteJSON(root, "shutdown.json", stop); err != nil {
		return errors.Join(stopErr, err)
	}
	if stopErr != nil {
		return fmt.Errorf("stop the gateway: %w", stopErr)
	}
	return nil
}

func wait(ctx context.Context, at time.Time) {
	t := time.NewTimer(time.Until(at))
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

func apply(s scenario.Step, fake *fakeup.Server, clock *record.Clock, out *record.Writer) {
	detail := s.Note
	for _, a := range s.Accounts {
		var ids []string
		switch s.Kind {
		case "set":
			fake.Set(a, s.Mode)
		case "reset":
			fake.Reset(a)
		case "kill":
			ids = fake.Kill(a)
			if len(ids) > 0 {
				detail += fmt.Sprintf(" [%s: %d stream(s) cut]", a, len(ids))
			}
		}
		out.Put(record.Event{TNS: clock.Since(), Kind: s.EventKind(), Account: a, Detail: s.Note, Requests: ids})
	}
	out.Put(record.Event{TNS: clock.Since(), Kind: "note", Detail: detail})
}

func timeline(ctx context.Context, steps []scenario.Step, fake *fakeup.Server, clock *record.Clock, out *record.Writer) {
	for _, s := range steps {
		wait(ctx, clock.Zero().Add(s.At))
		if ctx.Err() != nil {
			return
		}
		apply(s, fake, clock, out)
	}
}

func machineRoots(dir, private, bin string) map[string]string {
	roots := map[string]string{"the run directory": dir, "the private diagnostics directory": private, "the directory of the gateway binary": filepath.Dir(bin)}
	if home, err := os.UserHomeDir(); err == nil {
		roots["the home directory"] = home
	}
	if wd, err := os.Getwd(); err == nil {
		roots["the working directory"] = wd
	}
	return roots
}

func publishLog(root *os.Root, private, dir, bin string) error {
	raw, err := os.ReadFile(filepath.Join(filepath.Clean(private), "godwit.raw.log"))
	if err != nil {
		return fmt.Errorf("read gateway log: %w", err)
	}
	text := string(raw)
	for _, r := range []struct{ from, to string }{{private, "<private>"}, {dir, "."}, {filepath.Dir(bin), "<bin>"}} {
		if r.from != "" && r.from != "/" {
			text = strings.ReplaceAll(text, r.from, r.to)
		}
	}
	if wd, err := os.Getwd(); err == nil && wd != "/" {
		text = strings.ReplaceAll(text, wd, "<cwd>")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "/" && home != "" {
		text = strings.ReplaceAll(text, home, "~")
	}
	return writeNew(root, "godwit.log", []byte(text))
}

func scanRoots(root *os.Root, roots map[string]string) error {
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := root.ReadFile(p)
		if err != nil {
			return fmt.Errorf("scan %s: %w", p, err)
		}
		if strings.HasSuffix(p, ".gz") {
			z, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				return fmt.Errorf("scan %s: %w", p, err)
			}
			if b, err = io.ReadAll(io.LimitReader(z, 1<<32)); err != nil {
				return fmt.Errorf("scan %s: %w", p, err)
			}
		}
		for label, r := range roots {
			if r != "" && r != "/" && bytes.Contains(b, []byte(r)) {
				return fmt.Errorf("%s contains %s: the run is not relocatable", p, label)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan the published files: %w", err)
	}
	return nil
}
