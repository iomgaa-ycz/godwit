package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	revision       = "ba319a7587923fc7a4ea3859658244d591261a59"
	syntheticKey   = "test-ref-key"
	captureCommand = "go run ./tools/refcapture"
)

type source struct {
	Project     string `json:"project"`
	Commit      string `json:"commit"`
	Command     string `json:"command"`
	GeneratedAt string `json:"generated_at"`
}

type wireRequest struct {
	Method        string          `json:"method"`
	Host          string          `json:"host"`
	Path          string          `json:"path"`
	BearerMatches bool            `json:"bearer_matches_synthetic_key"`
	ContentType   string          `json:"content_type"`
	Accept        string          `json:"accept"`
	Body          json.RawMessage `json:"body"`
}

type sample struct {
	Source          source          `json:"source"`
	Scenario        string          `json:"scenario"`
	Preset          string          `json:"preset"`
	ClientRequest   json.RawMessage `json:"client_request"`
	UpstreamSSE     string          `json:"upstream_sse"`
	UpstreamRequest wireRequest     `json:"upstream_request"`
	ClientStatus    int             `json:"client_status"`
	ClientResponse  json.RawMessage `json:"client_response,omitempty"`
	ClientSSE       string          `json:"client_sse,omitempty"`
}

func main() {
	ref := flag.String("reference", "reference/magpie", "read-only reference repository")
	out := flag.String("out", "tools/refcapture/testdata", "sample directory")
	check := flag.Bool("check", false, "compare regenerated samples, ignoring generation time")
	flag.Parse()
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx, cancel := context.WithTimeout(root, 10*time.Minute)
	err := run(ctx, *ref, *out, *check)

	cancel()
	stop()
	if err != nil {
		slog.Error("reference capture failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, ref, out string, check bool) (err error) {
	started := time.Now()
	tmp, err := os.MkdirTemp("", "godwit-refcapture-")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() {
		if !errors.Is(err, errBuildCleanup) {
			err = errors.Join(err, os.RemoveAll(tmp))
		}
	}()
	src := filepath.Join(tmp, "source")
	if err := os.Mkdir(src, 0o700); err != nil {
		return fmt.Errorf("create export directory: %w", err)
	}
	if err := export(ctx, ref, src); err != nil {
		return err
	}
	binary := filepath.Join(tmp, "magpie")
	if err := buildReference(ctx, src, binary); err != nil {
		return err
	}
	proxy, ca, err := newIntercept()
	if err != nil {
		return err
	}
	defer proxy.close()
	caPath := filepath.Join(tmp, "ca.pem")
	if err := os.WriteFile(caPath, ca, 0o600); err != nil {
		return fmt.Errorf("write temporary CA: %w", err)
	}
	var samples []sample
	for _, s := range scenarios() {
		home := filepath.Join(tmp, s.Scenario)
		if err := os.MkdirAll(home, 0o700); err != nil {
			return fmt.Errorf("create isolated home: %w", err)
		}
		if err := capture(ctx, binary, home, caPath, proxy, &s); err != nil {
			return fmt.Errorf("%s: %w", s.Scenario, err)
		}
		samples = append(samples, s)
	}
	if err := saveSamples(samples, out, check); err != nil {
		return err
	}
	proxy.mu.Lock()
	denied := append([]string(nil), proxy.denied...)
	proxy.mu.Unlock()
	slog.Info("capture complete; only local proxy handled upstream traffic", "elapsed", time.Since(started).String(), "denied_targets", denied)
	return nil
}

var errBuildCleanup = errors.New("build scope cleanup could not be confirmed; temporary directory retained")

func buildReference(ctx context.Context, src, binary string) error {
	unit := filepath.Base(filepath.Dir(src)) + ".scope"
	build := exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "--unit="+unit, "-q", "-p", "MemoryMax=8G", "-p", "MemorySwapMax=0", "-p", "KillMode=control-group", "go", "build", "-tags", "nogui", "-trimpath", "-buildvcs=false", "-o", binary, ".") //nolint:gosec
	build.Dir = src
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOMAXPROCS=2", "GOFLAGS=-p=2")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	buildErr := build.Run()

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := stopBuildScope(cleanupCtx, unit); err != nil {
		return errors.Join(buildErr, errBuildCleanup, err)
	}
	if buildErr != nil {
		return fmt.Errorf("build archived reference: %w", buildErr)
	}
	return nil
}

func stopBuildScope(ctx context.Context, unit string) error {
	stop := exec.CommandContext(ctx, "systemctl", "--user", "stop", unit) //nolint:gosec
	if out, err := stop.CombinedOutput(); err != nil {

		show := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=LoadState", "--value", unit) //nolint:gosec
		state, showErr := show.Output()
		if showErr == nil && strings.TrimSpace(string(state)) == "not-found" {
			return nil
		}
		return fmt.Errorf("stop reference build scope %s: %w (%s)", unit, errors.Join(err, showErr), strings.TrimSpace(string(out)))
	}
	return nil
}

func saveSamples(samples []sample, out string, check bool) error {
	if err := os.MkdirAll(out, 0o750); err != nil {
		return fmt.Errorf("create sample directory: %w", err)
	}
	for _, s := range samples {
		name := filepath.Join(out, s.Scenario+".json")
		if check {
			old, err := os.ReadFile(name) //nolint:gosec
			if err != nil {
				return fmt.Errorf("read existing sample: %w", err)
			}
			var prior sample
			if err := json.Unmarshal(old, &prior); err != nil {
				return fmt.Errorf("decode existing sample: %w", err)
			}
			s.Source.GeneratedAt = prior.Source.GeneratedAt
			b, err := json.MarshalIndent(s, "", "  ")
			if err != nil {
				return fmt.Errorf("encode comparison sample: %w", err)
			}
			if !bytes.Equal(bytes.TrimSpace(old), b) {
				return fmt.Errorf("sample differs: %s", name)
			}
		} else {
			b, err := json.MarshalIndent(s, "", "  ")
			if err != nil {
				return fmt.Errorf("encode captured sample: %w", err)
			}
			if err := os.WriteFile(name, append(b, '\n'), 0o600); err != nil {
				return fmt.Errorf("write sample: %w", err)
			}
		}
		b, err := os.ReadFile(name) //nolint:gosec
		if err != nil {
			return fmt.Errorf("hash sample: %w", err)
		}
		slog.Info("sample verified", "scenario", s.Scenario, "sha256", fmt.Sprintf("%x", sha256.Sum256(b)))
	}
	return nil
}

func export(ctx context.Context, ref, dst string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", ref, "archive", revision) //nolint:gosec
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("open archive pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start git archive: %w", err)
	}
	extractErr := extract(tar.NewReader(pipe), dst)
	if extractErr == nil {
		if _, err := io.Copy(io.Discard, pipe); err != nil {
			extractErr = fmt.Errorf("drain archive output: %w", err)
		}
	}
	if extractErr != nil {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			extractErr = errors.Join(extractErr, err)
		}
	}
	return errors.Join(extractErr, cmd.Wait())
}

func extract(tr *tar.Reader, dst string) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !filepath.IsLocal(name) {
			return errors.New("archive has nonlocal entry")
		}
		if strings.HasPrefix(filepath.Base(name), ".env") {
			return errors.New("archive contains forbidden environment file")
		}
		path := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o700); err != nil {
				return fmt.Errorf("create archive directory: %w", err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return fmt.Errorf("create archive parent: %w", err)
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec
			if err != nil {
				return fmt.Errorf("create archive file: %w", err)
			}
			_, copyErr := io.CopyN(f, tr, h.Size)
			if err := errors.Join(copyErr, f.Close()); err != nil {
				return fmt.Errorf("write archive file: %w", err)
			}
		default:
			return fmt.Errorf("unsupported archive entry type %d", h.Typeflag)
		}
	}
}

func runtimeEnv(home, ca, proxy, addr string) []string {
	return []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + home + "/config", "XDG_CACHE_HOME=" + home + "/cache", "TMPDIR=" + home,
		"SSL_CERT_FILE=" + ca, "SSL_CERT_DIR=" + home + "/no-system-certs", "HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy, "ALL_PROXY=" + proxy, "NO_PROXY=",
		"MAGPIE_ADDR=" + addr, "MAGPIE_NO_ACCOUNTS=1", "MAGPIE_NO_STATS=1", "MAGPIE_PARTNERS=off", "GOMAXPROCS=2",
	}
}

func capture(ctx context.Context, binary, home, ca string, p *intercept, s *sample) (err error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("reserve gateway port: %w", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return fmt.Errorf("release gateway port: %w", err)
	}
	env := runtimeEnv(home, ca, p.server.URL, addr)
	ports := make(map[uint16]bool)
	for _, address := range []string{addr, strings.TrimPrefix(p.server.URL, "http://")} {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("parse local guard address: %w", err)
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return fmt.Errorf("parse local guard port: %w", err)
		}
		ports[uint16(n)] = true
	}
	add, err := startReference(ctx, binary, home, env, []string{"provider", "add", s.Preset, syntheticKey, "models=qwen3.6-plus"}, ports)
	if err != nil {
		return err
	}
	if err := add.wait(); err != nil {
		return fmt.Errorf("configure reference provider: %w", err)
	}
	if err := configureProxy(home, p.server.URL); err != nil {
		return err
	}
	p.mu.Lock()
	p.answer, p.requests = s.UpstreamSSE, nil
	p.mu.Unlock()
	cmd, err := startReference(ctx, binary, home, env, []string{"serve"}, ports)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, cmd.stop())
		slog.Info("reference network guard stopped", "scenario", s.Scenario, "denied_syscalls", add.blocked.Load()+cmd.blocked.Load())
	}()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()
	url := "http://" + addr
	if err := ready(ctx, client, url); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/chat/completions", bytes.NewReader(s.ClientRequest))
	if err != nil {
		return fmt.Errorf("build client request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call reference: %w", err)
	}
	b, readErr := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err := errors.Join(readErr, res.Body.Close()); err != nil {
		return fmt.Errorf("read reference response: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("reference returned %d: %s", res.StatusCode, b)
	}
	s.ClientStatus = res.StatusCode
	if strings.Contains(res.Header.Get("Content-Type"), "text/event-stream") {
		s.ClientSSE = string(b)
	} else {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(b, &object); err != nil {
			return fmt.Errorf("decode reference response: %w", err)
		}
		delete(object, "created")
		delete(object, "id")
		s.ClientResponse, err = json.Marshal(object)
		if err != nil {
			return fmt.Errorf("normalize reference response: %w", err)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		return fmt.Errorf("expected one upstream chat request, got %d", len(p.requests))
	}
	s.UpstreamRequest = p.requests[0]
	s.Source = source{Project: "magpie", Commit: revision, Command: captureCommand, GeneratedAt: time.Now().UTC().Format(time.RFC3339)}
	return nil
}

func ready(ctx context.Context, client *http.Client, url string) error {
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for gateway: %w", ctx.Err())
		case <-deadline.C:
			return errors.New("reference gateway did not start")
		case <-tick.C:
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/models", nil)
			if err != nil {
				return fmt.Errorf("build readiness request: %w", err)
			}
			res, err := client.Do(req)
			if err == nil {
				if err := res.Body.Close(); err != nil {
					return fmt.Errorf("close readiness response: %w", err)
				}
				if res.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
	}
}

func configureProxy(home, proxy string) error {
	path := filepath.Join(home, "config", "magpie", "providers.json")
	b, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return fmt.Errorf("read synthetic provider: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("decode synthetic provider file: %w", err)
	}
	var providers []map[string]any
	if err := json.Unmarshal(doc["providers"], &providers); err != nil {
		return fmt.Errorf("decode synthetic provider: %w", err)
	}
	if len(providers) != 1 || providers[0]["key"] != syntheticKey {
		return errors.New("unexpected synthetic provider configuration")
	}
	providers[0]["proxy"] = proxy
	doc["providers"], err = json.Marshal(providers)
	if err != nil {
		return fmt.Errorf("encode synthetic provider: %w", err)
	}
	b, err = json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("encode synthetic provider file: %w", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return fmt.Errorf("write synthetic provider proxy: %w", err)
	}
	return nil
}
