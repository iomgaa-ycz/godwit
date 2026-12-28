package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

var errAdminCredentialInput = errors.New("cannot read credential from standard input")

func adminAccountBody(ctx context.Context, operation string, fs *flag.FlagSet, opts *adminOptions, body map[string]any, input *os.File, stderr io.Writer) error {
	field, fileFlag := "definition", "definition"
	if operation == "update_account" {
		field, fileFlag = "patch", "patch"
	}
	values := map[string]any{}
	supplied := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = true })
	if supplied[fileFlag] {
		raw, err := os.ReadFile(*opts.fields[fileFlag])
		if err != nil {
			return fmt.Errorf("cannot read -%s file", fileFlag)
		}
		values = adminJSONObject(raw)
		if values == nil {
			return fmt.Errorf("-%s must contain one JSON object with unique field names", fileFlag)
		}
	}
	for _, name := range []string{"adapter", "models", "settings", "proxy", "auto_models", "exclude_models"} {
		flagName := strings.ReplaceAll(name, "_", "-")
		if !supplied[flagName] {
			continue
		}
		for key := range values {
			if strings.EqualFold(key, name) {
				return fmt.Errorf("-%s conflicts with -%s field", flagName, fileFlag)
			}
		}
		switch name {
		case "models":
			values[name] = adminModels(*opts.fields[flagName])
		case "settings":
			settings := adminJSONObject([]byte(*opts.fields[flagName]))
			if settings == nil {
				return errors.New("-settings must be a JSON object with unique field names")
			}
			values[name] = settings
		case "auto_models":
			values[name] = *opts.bools[flagName]
		case "exclude_models":
			values[name] = adminPatterns(*opts.fields[flagName])
		default:
			values[name] = *opts.fields[flagName]
		}
	}
	hasCredential := false
	for key := range values {
		if strings.EqualFold(key, "credential") {
			hasCredential = true
		}
	}
	if operation == "create_account" && !hasCredential || operation == "update_account" && opts.credential {
		if hasCredential {
			return errors.New("-credential conflicts with -patch field")
		}
		credential, err := readAdminCredential(ctx, input, stderr)
		if err != nil {
			return errAdminCredentialInput
		}
		values["credential"] = credential
	}
	if preset := opts.fields["preset"]; preset != nil && supplied["preset"] {
		body["preset"] = *preset
	}
	body[field] = values
	return nil
}

func adminJSONObject(raw []byte) map[string]any {
	if !jsontext.Value(raw).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return nil
	}
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&object) != nil {
		return nil
	}
	return object
}

func readAdminCredential(ctx context.Context, input *os.File, stderr io.Writer) (string, error) {
	return readSecretInput(ctx, input, stderr, "Credential: ")
}

func readSecretInput(ctx context.Context, input *os.File, stderr io.Writer, prompt string) (secret string, err error) {
	restore, err := credentialEcho(input)
	if err != nil {
		return "", err
	}
	var raw []byte
	if restore != nil {
		defer func() {
			if restoreErr := restore(); restoreErr != nil {
				secret = ""
				err = restoreErr
			}
		}()
		if _, err = io.WriteString(stderr, prompt); err != nil {
			return "", fmt.Errorf("write credential prompt: %w", err)
		}
		raw, err = readCredentialInput(ctx, input, true)
		if _, writeErr := io.WriteString(stderr, "\n"); err == nil {
			err = writeErr
		}
	} else {
		raw, err = readCredentialInput(ctx, input, false)
	}
	defer clear(raw)
	if err != nil {
		return "", fmt.Errorf("read credential: %w", err)
	}
	return string(bytes.TrimRight(raw, "\r\n")), nil
}

func adminResponseIdentifier(operation, path string) bool {
	switch operation {
	case "create_account", "update_account", "delete_account":
		if path == "/account" {
			return true
		}
		if !strings.HasPrefix(path, "/reload/") {
			return false
		}
		path = strings.TrimPrefix(path, "/reload")
	case "codex_login_status", "codex_login_cancel":
		return path == "/account" || path == "/session"
	default:
		return false
	}
	parts := strings.Split(path, "/")
	return len(parts) == 4 && parts[1] == "results" && parts[3] == "source" ||
		len(parts) == 3 && parts[1] == "watch_errors"
}

func reflectedAccountSecret(text string, body map[string]any) bool {
	if proxy, ok := body["proxy"].(string); ok && proxy != "" && strings.Contains(text, proxy) {
		return true
	}
	for _, field := range []string{"definition", "patch"} {
		object, ok := body[field].(map[string]any)
		if !ok {
			continue
		}
		for name, value := range object {
			if strings.EqualFold(name, "credential") || strings.EqualFold(name, "proxy") {
				secret, ok := value.(string)
				if ok && secret != "" && strings.Contains(text, secret) {
					return true
				}
			}
		}
	}
	return false
}
