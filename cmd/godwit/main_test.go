package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	restoreDefaultLogger(t)
	empty := filepath.Join(t.TempDir(), "empty.yaml")
	write(t, empty, "")
	tests := []struct {
		name   string
		args   []string
		status int
		stdout string
		stderr []string
	}{
		{"no command", nil, 2, "", []string{"Usage of godwit", "serve -config", "refresh-models"}},
		{"serve missing config", []string{"serve"}, 2, "", []string{"-config is required", "Usage of godwit serve", "-log-level"}},
		{"unknown flag", []string{"serve", "-nope"}, 2, "", []string{"-nope", "Usage of godwit serve"}},
		{"extra argument", []string{"serve", "-config", empty, "extra"}, 2, "", []string{"unexpected argument extra"}},
		{"bad log level", []string{"serve", "-config", empty, "-log-level", "verbose"}, 2, "", []string{"-log-level", "verbose"}},
		{"help", []string{"-h"}, 0, "", []string{"Usage of godwit"}},
		{"version", []string{"version"}, 0, "godwit dev\n", nil},
		{"version with a level", []string{"version", "-log-level", "warn"}, 2, "", []string{"Usage of godwit"}},
		{"old version", []string{"-version"}, 2, "", []string{"Usage of godwit"}},
		{"old config", []string{"-config", empty}, 2, "", []string{"Usage of godwit"}},
		{"unknown command", []string{"unknown"}, 2, "", []string{"Usage of godwit"}},
		{"configuration with an error", []string{"serve", "-config", empty}, 1, "", []string{`"level":"ERROR"`, empty}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := cli(context.Background(), tt.args, &stdout, &stderr); got != tt.status {
				t.Errorf("status %d, want %d\nstderr: %s", got, tt.status, &stderr)
			}
			if stdout.String() != tt.stdout {
				t.Errorf("stdout %q, want %q", &stdout, tt.stdout)
			}
			for _, w := range tt.stderr {
				if !strings.Contains(stderr.String(), w) {
					t.Errorf("stderr lacks %q:\n%s", w, &stderr)
				}
			}
		})
	}
}

func TestCLILogLevel(t *testing.T) {
	restoreDefaultLogger(t)

	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"object":"list","data":[{"id":"test-model"}]}`); err != nil {
			return
		}
	}))
	t.Cleanup(u.Close)
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: process-record-test\n", map[string]string{"a1": accountFile(u.URL)}, stateInFile)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range []struct {
		args    []string
		started bool
	}{
		{[]string{"serve", "-config", d.config}, true},
		{[]string{"serve", "-config", d.config, "-log-level", "warn"}, false},
	} {
		stderr := &logBuf{}
		if got := cli(ctx, tt.args, io.Discard, stderr); got != 0 {
			t.Fatalf("%v: status %d, want 0\nstderr: %s", tt.args, got, stderr)
		}
		if got := strings.Contains(stderr.String(), `"msg":"godwit started"`); got != tt.started {
			t.Errorf("%v: start-up record in the log is %v, want %v\nstderr: %s", tt.args, got, tt.started, stderr)
		}
		if !tt.started && stderr.String() != "" {
			t.Errorf("%v: stderr is not empty at warn level: %s", tt.args, stderr)
		}
	}
}

func TestCLISetsTheDefaultLogger(t *testing.T) {
	restoreDefaultLogger(t)
	stderr := &logBuf{}
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile("http://upstream.test")}, stateInFile)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := cli(ctx, []string{"serve", "-config", d.config, "-log-level", "warn"}, io.Discard, stderr); got != 0 {
		t.Fatalf("status %d, want 0\nstderr: %s", got, stderr)
	}
	slog.Warn("probe of the default logger")
	if line := stderr.String(); !strings.Contains(line, `"level":"WARN"`) || !strings.Contains(line, `"msg":"probe of the default logger"`) {
		t.Errorf("the default logger did not write a JSON line to the standard error of cli: %q", line)
	}
}
