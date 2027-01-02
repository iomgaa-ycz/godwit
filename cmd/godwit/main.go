package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/logsink"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

var version = "dev"

func wireVersion() { buildinfo.Version = version }

const (
	exitFailure = 1

	exitUsage = 2
)

const logFlushWait = 5 * time.Second

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

func main() {
	wireVersion()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func cli(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return rootUsage(stderr)
	}
	switch args[0] {
	case "serve":
		return serveCLI(ctx, args[1:], stderr)
	case "admin":
		return adminOfflineCLI(ctx, args[1:], os.Stdin, stdout, stderr)
	case "version":
		if len(args) != 1 {
			return rootUsage(stderr)
		}
		if _, err := io.WriteString(stdout, "godwit "+buildinfo.Version+"\n"); err != nil {
			return exitFailure
		}
		return 0
	case "-h", "--help", "help":
		rootUsage(stderr)
		return 0
	default:
		return adminCLI(ctx, args, stdout, stderr)
	}
}

func rootUsage(stderr io.Writer) int {
	_, _ = io.WriteString(stderr, "Usage of godwit: serve -config <file> [-log-level <level>] | version | accounts list/show/add/update/delete/clear-cooldown/reset-breaker/restore/refresh-models | presets | calls list/show/stats | events list/show | counters | status | config show | plugins list | pricing show | budgets list | capabilities | users list/show/disable/access | groups list/show/create/update/delete | projects list/show/create/update/delete | projects members grant/revoke | keys list/show/disable | my sources list | my projects list/show | my calls list/show/stats | my keys list/show/disable | my budgets list | my tokens list/revoke | reload | codex login/import/login-status/login-cancel/relogin | admin init/reset-password -config <file>\n")
	return exitUsage
}

func serveCLI(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("godwit serve", flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "path of the configuration file (required)")
	level := slog.LevelInfo
	fs.Func("log-level", "log level: debug, info, warn or error (default info)", func(s string) error {
		l, ok := logLevels[s]
		if !ok {
			return errors.New("want debug, info, warn or error")
		}
		level = l
		return nil
	})
	if err := fs.Parse(args); err != nil {

		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}

	logs := logsink.New(ctx, stderr, &slog.HandlerOptions{Level: level})
	defer logs.Close(ctx, logFlushWait)
	log := slog.New(redact.WrapHandler(logs.Handler()))

	slog.SetDefault(log)
	switch {
	case fs.NArg() > 0:
		return usageError(fs, stderr, "unexpected argument "+fs.Arg(0))
	case *configPath == "":
		return usageError(fs, stderr, "-config is required")
	}
	if err := run(ctx, *configPath, log, logs); err != nil {
		log.Error("godwit failed", "err", err)
		return exitFailure
	}
	return 0
}

func usageError(fs *flag.FlagSet, stderr io.Writer, msg string) int {
	if _, err := fmt.Fprintf(stderr, "godwit: %s\n", msg); err == nil {
		fs.Usage()
	}
	return exitUsage
}
