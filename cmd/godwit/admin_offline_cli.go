package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/config"
)

var (
	errOfflineInput    = errors.New("cannot read the username or password from standard input")
	errOfflineMismatch = errors.New("the two passwords differ")
	errOfflineLines    = errors.New("standard input must hold exactly the password, preceded by a line with the username when -username is not given")
	errOfflineNoAdmin  = errors.New("the configuration has no admin section; set admin.state_dir first")
)

func adminOfflineCLI(ctx context.Context, args []string, input *os.File, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "init" && args[0] != "reset-password" {
		return rootUsage(stderr)
	}
	reset := args[0] == "reset-password"
	fs := flag.NewFlagSet("godwit admin "+args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "path of the configuration file (required)")
	username := fs.String("username", "", "name of the administrator")
	fs.Usage = func() {
		fs.SetOutput(stderr)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	positional, err := parseAdminArgs(fs, args[1:])
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case err != nil:
		return usageError(fs, stderr, err.Error())
	case len(positional) != 0:
		return usageError(fs, stderr, "unexpected argument; the password is read from standard input only")
	case *configPath == "":
		return usageError(fs, stderr, "-config is required")
	case reset && *username == "":
		return usageError(fs, stderr, "-username is required")
	}
	message, err := runOffline(ctx, *configPath, *username, reset, input, stderr)
	if err != nil {
		return adminFailure(stderr, err.Error())
	}
	if _, err := io.WriteString(stdout, message+"\n"); err != nil {
		return exitFailure
	}
	return 0
}

func runOffline(ctx context.Context, configPath, username string, reset bool, input *os.File, stderr io.Writer) (message string, err error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return "", loadConfigError(configPath, err)
	}
	if cfg.Admin == nil {
		return "", errOfflineNoAdmin
	}
	st, err := store.Open(cfg.Admin.StateDir)
	if errors.Is(err, store.ErrStateLocked) {
		return "", fmt.Errorf("%w; stop the running server first", err)
	}
	if err != nil {
		return "", fmt.Errorf("open management state: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			message, err = "", errors.Join(err, fmt.Errorf("close management state: %w", closeErr))
		}
	}()
	if reset {
		if _, known := st.UserByUsername(username); !known {
			return "", store.ErrUserNotFound
		}
	} else if st.Initialized() {
		return "", store.ErrAlreadyInitialized
	}
	name, password, err := offlineIdentity(ctx, username, input, stderr)
	if err != nil {
		return "", err
	}
	actor := store.AuditActor{AuthMethod: store.AuthCLIOffline}
	if reset {
		user, err := st.ResetPassword(name, password, actor, time.Now())
		if err != nil {
			return "", fmt.Errorf("reset password: %w", err)
		}
		return fmt.Sprintf("password of %s reset; all of this user's sessions and gwa_ tokens are revoked and the password must be changed at the next sign-in", user.Username), nil
	}
	user, err := st.InitFirstAdmin(name, password, actor, time.Now())
	if err != nil {
		return "", fmt.Errorf("create the first administrator: %w", err)
	}
	return fmt.Sprintf("administrator %s created; start the server and sign in at /admin/", user.Username), nil
}

func offlineIdentity(ctx context.Context, username string, input *os.File, stderr io.Writer) (name, password string, err error) {
	restore, err := credentialEcho(input)
	if err != nil {
		return "", "", errOfflineInput
	}
	if restore == nil {
		return pipedIdentity(ctx, username, input)
	}
	if err := restore(); err != nil {
		return "", "", errOfflineInput
	}
	if username == "" {
		if _, err := io.WriteString(stderr, "Username: "); err != nil {
			return "", "", errOfflineInput
		}
		raw, err := readCredentialInput(ctx, input, true)
		if err != nil {
			return "", "", errOfflineInput
		}
		username = strings.TrimRight(string(raw), "\r\n")
	}
	if err := store.ValidateUsername(username); err != nil {
		return "", "", fmt.Errorf("check username: %w", err)
	}
	password, err = readSecretInput(ctx, input, stderr, "Password: ")
	if err != nil {
		return "", "", errOfflineInput
	}
	if err := store.ValidatePassword(password); err != nil {
		return "", "", fmt.Errorf("check password: %w", err)
	}
	repeated, err := readSecretInput(ctx, input, stderr, "Repeat password: ")
	if err != nil {
		return "", "", errOfflineInput
	}
	if repeated != password {
		return "", "", errOfflineMismatch
	}
	return username, password, nil
}

func pipedIdentity(ctx context.Context, username string, input *os.File) (name, password string, err error) {
	raw, err := readCredentialInput(ctx, input, false)
	defer clear(raw)
	if err != nil {
		return "", "", errOfflineInput
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	if username == "" && len(lines) == 2 {
		return lines[0], lines[1], nil
	}
	if username != "" && len(lines) == 1 {
		return username, lines[0], nil
	}
	return "", "", errOfflineLines
}
