//go:build live

package main_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	liveGLMBaseURL      = "GODWIT_LIVE_GLM_BASE_URL"
	liveGLMKey          = "GODWIT_LIVE_GLM_API_KEY"
	liveGLMModel        = "GODWIT_LIVE_GLM_MODEL"
	liveTypeSafeBaseURL = "GODWIT_LIVE_TYPESAFE_BASE_URL"
	liveTypeSafeKey     = "GODWIT_LIVE_TYPESAFE_API_KEY"
	liveTypeSafeModel   = "GODWIT_LIVE_TYPESAFE_MODEL"

	liveCallerHeader = "X-Godwit-Key"

	liveBuildLimit = 3 * time.Minute
	liveReadyLimit = 15 * time.Second
	liveExitLimit  = 10 * time.Second
	liveCallLimit  = 2 * time.Minute

	liveChatBody = `{"model":%s,"messages":[{"role":"user","content":"回答一个字：好"}],"max_tokens":1024}`
)

var liveTrouble = regexp.MustCompile(`(?i)(?:status|code)\W{0,4}(?:429|5\d\d)\b|too many requests|rate.?limit|quota|额度|insufficient|"level":"(?:warn|error)"`)

func liveDotenv(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", ".env"))
	if err != nil {
		t.Fatalf("read the repository's .env: %v", err)
	}
	vars := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatal("a line of .env has no '='")
		}
		vars[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	for _, k := range []string{liveGLMBaseURL, liveGLMKey, liveGLMModel, liveTypeSafeBaseURL, liveTypeSafeKey, liveTypeSafeModel} {
		if vars[k] == "" {
			t.Fatalf(".env has no %s", k)
		}
	}
	return vars
}

func liveSay(keys []string, format string, args ...any) string {
	s := fmt.Sprintf(format, args...)
	for _, k := range keys {
		if strings.Contains(s, k) {
			return "<line withheld: it contains a key>"
		}
	}
	return s
}

func liveBuild(t *testing.T, out string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), liveBuildLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", out, "./cmd/godwit") //nolint:gosec
	cmd.Dir = filepath.Join("..", "..")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/godwit: %v\n%s", err, b)
	}
}

func liveFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close the probe listener: %v", err)
	}
	return addr
}

func liveWriteAccount(t *testing.T, dir, id, adapter, model, key, baseURL string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"adapter":    adapter,
		"models":     []string{model},
		"credential": key,
		"settings":   map[string]string{"base_url": baseURL},
	})
	if err != nil {
		t.Fatalf("encode account %s: %v", id, err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), b, 0o600); err != nil {
		t.Fatalf("write account %s: %v", id, err)
	}
}

type liveProc struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func liveStart(t *testing.T, bin, cfgPath, logPath string) *liveProc {
	t.Helper()
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec
	if err != nil {
		t.Fatalf("create the log file: %v", err)
	}
	defer logFile.Close() //nolint:errcheck

	cmd := exec.CommandContext(t.Context(), bin, "serve", "-config", cfgPath) //nolint:gosec
	cmd.Stderr = logFile

	cmd.Env = append(os.Environ(), "NO_PROXY=open.bigmodel.cn")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start godwit: %v", err)
	}
	p := &liveProc{cmd: cmd, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() { <-p.done })
	return p
}

func (p *liveProc) waitListening(t *testing.T, addr string) {
	t.Helper()
	dialer := &net.Dialer{Timeout: time.Second}
	limit := time.NewTimer(liveReadyLimit)
	defer limit.Stop()
	for {
		conn, err := dialer.DialContext(t.Context(), "tcp", addr)
		if err == nil {
			if err := conn.Close(); err != nil {
				t.Fatalf("close the probe connection: %v", err)
			}
			return
		}
		select {
		case <-p.done:
			t.Fatalf("godwit exited before it listened: %v", p.err)
		case <-limit.C:
			t.Fatalf("godwit did not listen on %s within %v", addr, liveReadyLimit)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func liveCall(t *testing.T, client *http.Client, url, callerKey string, body []byte) (int, []byte, time.Duration) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build the request to %s: %v", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(liveCallerHeader, callerKey)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	answer, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); err == nil {
		err = closeErr
	}
	took := time.Since(start)
	if err != nil {
		t.Fatalf("read the answer of %s: %v", url, err)
	}
	return resp.StatusCode, answer, took
}

func liveUsage(answer []byte, in, out string) string {
	field := func(path string) string {
		if r := gjson.GetBytes(answer, path); r.Exists() {
			return r.Raw
		}
		return "absent"
	}
	return "input " + field(in) + ", output " + field(out)
}

func TestLiveProcess(t *testing.T) {
	env := liveDotenv(t)
	glmKey, typeSafeKey := env[liveGLMKey], env[liveTypeSafeKey]
	glmModel, typeSafeModel := env[liveGLMModel], env[liveTypeSafeModel]
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("make the caller key: %v", err)
	}
	callerKey := "live-caller-" + hex.EncodeToString(raw)
	keys := []string{glmKey, typeSafeKey, callerKey}

	dir := t.TempDir()
	bin := filepath.Join(dir, "godwit")
	liveBuild(t, bin)

	dataDir := filepath.Join(dir, "data")
	accountsDir := filepath.Join(dataDir, "accounts")

	stateDir := filepath.Join(dataDir, "state")
	for _, d := range []string{accountsDir, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("create %s: %v", d, err)
		}
	}
	liveWriteAccount(t, accountsDir, "glm", "openai-compat", glmModel, glmKey, env[liveGLMBaseURL])
	liveWriteAccount(t, accountsDir, "typesafe", "typesafe", typeSafeModel, typeSafeKey, env[liveTypeSafeBaseURL])
	addr := liveFreeAddr(t)
	cfgPath := filepath.Join(dir, "config.yaml")

	cfg := fmt.Sprintf(`listen: %s
data_dir: %s
plugins:
  - id: openai-chat
  - id: typesafe-systemone
  - id: static-keys
    config:
      keys:
        - id: live
          key: %s
  - id: chat
  - id: systemone
  - id: openai-compat
  - id: typesafe
  - id: file
    config:
      dir: %s
`, strconv.Quote(addr), strconv.Quote(dataDir), strconv.Quote(callerKey), strconv.Quote(stateDir))
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write the config file: %v", err)
	}

	logPath := filepath.Join(dir, "godwit.log")
	p := liveStart(t, bin, cfgPath, logPath)
	p.waitListening(t, addr)

	client := &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		Timeout:   liveCallLimit,
	}
	base := "http://" + addr

	chatBody := fmt.Sprintf(liveChatBody, strconv.Quote(glmModel))
	status, answer, took := liveCall(t, client, base+"/v1/chat/completions", callerKey, []byte(chatBody))
	if status != http.StatusOK {
		t.Fatal(liveSay(keys, "chat: status %d, body %s", status, answer))
	}
	if gjson.GetBytes(answer, "choices.0.message.content").String() == "" {
		t.Fatal(liveSay(keys, "chat: no content in %s", answer))
	}
	t.Log(liveSay(keys, "chat: %v; %s; answer %s", took.Round(time.Millisecond),
		liveUsage(answer, "usage.prompt_tokens", "usage.completion_tokens"), answer))

	sample, err := os.ReadFile(filepath.Join("..", "..", "internal", "e2e", "systemone", "testdata", "systemone_request.json"))
	if err != nil {
		t.Fatalf("read the System One sample: %v", err)
	}
	systemOneBody, err := sjson.SetBytes(sample, "model", typeSafeModel)
	if err != nil {
		t.Fatalf("set the System One model: %v", err)
	}
	status, answer, took = liveCall(t, client, base+"/v1/systemone", callerKey, systemOneBody)
	if status != http.StatusOK {
		t.Fatal(liveSay(keys, "system one: status %d, body %s", status, answer))
	}

	if a := gjson.GetBytes(answer, "answers.positive"); a.Get("type").String() != "noul" ||
		a.Get("noul").Type != gjson.Number || a.Get("noul").Float() < 0 || a.Get("noul").Float() > 1 {
		t.Fatal(liveSay(keys, "system one: answers.positive is %s, want a noul in [0,1]", a.Raw))
	}
	t.Log(liveSay(keys, "system one: %v; %s; answer %s", took.Round(time.Millisecond),
		liveUsage(answer, "usage.input_tokens", "usage.output_tokens"), answer))

	stop := time.Now()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	select {
	case <-p.done:
		t.Logf("exit after SIGTERM: %v", time.Since(stop).Round(time.Millisecond))
		if p.err != nil {
			t.Errorf("godwit ended with %v after SIGTERM, want status 0", p.err)
		}
	case <-time.After(liveExitLimit):
		t.Errorf("godwit did not exit within %v of SIGTERM", liveExitLimit)
		if err := p.cmd.Process.Kill(); err != nil {
			t.Fatalf("kill godwit: %v", err)
		}
		<-p.done
	}

	if _, err := os.Stat(filepath.Join(stateDir, "state.json")); err != nil {
		t.Errorf("no state file after the stop: %v", err)
	}

	logBytes, err := os.ReadFile(logPath) //nolint:gosec
	if err != nil {
		t.Fatalf("read the log file: %v", err)
	}
	logText := string(logBytes)
	nGLM, nTypeSafe, nCaller := strings.Count(logText, glmKey), strings.Count(logText, typeSafeKey), strings.Count(logText, callerKey)
	t.Logf("key occurrences in the log (%d bytes): GLM %d, TypeSafe %d, caller %d", len(logBytes), nGLM, nTypeSafe, nCaller)
	if nGLM != 0 || nTypeSafe != 0 || nCaller != 0 {
		t.Error("a key is in the process's log")
		return
	}
	var trouble []string
	for _, line := range strings.Split(logText, "\n") {
		if liveTrouble.MatchString(line) {
			trouble = append(trouble, line)
		}
	}
	t.Logf("log lines with 429, 5xx, quota words or a warn/error level: %d", len(trouble))
	for _, line := range trouble[:min(len(trouble), 20)] {
		t.Log(line)
	}
}
