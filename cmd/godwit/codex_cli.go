package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

func adminModels(text string) []any {
	models := []any{}
	for _, item := range strings.Split(text, ",") {
		name, alias, ok := strings.Cut(item, "=")
		if ok {
			models = append(models, map[string]string{"name": name, "alias": alias})
		} else {
			models = append(models, item)
		}
	}
	return models
}

func adminPatterns(text string) []any {
	out := []any{}
	for _, item := range strings.Split(text, ",") {
		out = append(out, item)
	}
	return out
}

func codexStartBody(fs *flag.FlagSet, opts *adminOptions, body map[string]any) error {
	supplied := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = true })
	if supplied["models"] {
		body["models"] = adminModels(*opts.fields["models"])
	}
	if supplied["auto-models"] {
		body["auto_models"] = *opts.bools["auto-models"]
	}
	if supplied["exclude-models"] {
		body["exclude_models"] = adminPatterns(*opts.fields["exclude-models"])
	}
	if supplied["proxy"] {
		body["proxy"] = *opts.fields["proxy"]
	}
	if supplied["settings"] {
		settings := adminJSONObject([]byte(*opts.fields["settings"]))
		if settings == nil {
			return errors.New("-settings must be a JSON object with unique field names")
		}
		body["settings"] = settings
	}
	return nil
}

func codexImportBody(fs *flag.FlagSet, opts *adminOptions, body map[string]any) error {
	path, ok := body["auth-file"].(string)
	if !ok {
		return errors.New("missing import parameters")
	}
	supplied := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = true })
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return errors.New("read Codex import failed")
	}
	defer clear(raw)
	delete(body, "auth-file")
	definition := map[string]any{"adapter": "codex", "credential": string(raw)}
	if supplied["models"] {
		definition["models"] = adminModels(*opts.fields["models"])
	}
	if supplied["auto-models"] {
		definition["auto_models"] = *opts.bools["auto-models"]
	}
	if supplied["exclude-models"] {
		definition["exclude_models"] = adminPatterns(*opts.fields["exclude-models"])
	}
	body["definition"] = definition
	return nil
}

func codexStatusResult(value map[string]json.RawMessage) (int, error) {
	var status string
	if json.Unmarshal(value["status"], &status) != nil {
		return 1, errors.New("invalid login status")
	}
	fields := adminFields{"session": adminScalar[string], "status": adminEnum("pending", "writing", "done", "failed", "expired", "cancelled"), "account": adminScalar[string]}
	if status == "done" {
		fields["plan_type"] = adminScalar[string]
	}
	if status == "failed" {
		fields["error"] = adminEnum("denied", "token_exchange_failed", "upstream_failed", "account_exists", "account_changed", "account_refused", "invalid_account", "adapter_unavailable", "account_write_failed", "write_uncertain", "internal_error", "account_mismatch")
	}
	if !fields.validObject(value) {
		return 1, errors.New("invalid login status fields")
	}
	var session string
	if json.Unmarshal(value["session"], &session) != nil || session == "" {
		return 1, errors.New("empty login session")
	}
	if status == "failed" || status == "expired" || status == "cancelled" {
		return 4, nil
	}
	return 0, nil
}

func codexLoginCLI(ctx context.Context, base *url.URL, doc admincontract.Document, start admincontract.Operation, startAction, key string, body map[string]any, rawOutput bool, stdout, stderr io.Writer) int {
	call := func(callCtx context.Context, action string, op admincontract.Operation, request map[string]any) ([]byte, int) {
		u := *base
		u.Path, u.RawPath = strings.TrimRight(u.Path, "/")+"/admin/v1/codex/login/"+action, ""
		return adminExchange(callCtx, "POST", u.String(), op, key, request, body, stderr)
	}
	data, code := call(ctx, startAction, start, body)
	if data == nil || code != 0 {
		if rawOutput && data != nil {
			if _, err := stdout.Write(data); err != nil {
				return 1
			}
		}
		return code
	}
	var begun struct {
		Session string `json:"session"`
		URL     string `json:"verification_url"`
		Code    string `json:"user_code"`
	}
	if json.Unmarshal(data, &begun) != nil || begun.Session == "" || begun.URL == "" || begun.Code == "" {
		return adminFailure(stderr, "invalid management response format")
	}
	sessionBody := map[string]any{"session": begun.Session}
	statusOp := doc.Paths["/admin/v1/codex/login/status"]["post"]
	cancelOp := doc.Paths["/admin/v1/codex/login/cancel"]["post"]
	cancelLogin := func() ([]byte, int) {
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		cancelData, cancelCode := call(cancelCtx, "cancel", cancelOp, sessionBody)
		var result struct{ Session, Status, Account string }
		if cancelData == nil || cancelCode == 3 || json.Unmarshal(cancelData, &result) != nil || result.Session != begun.Session || result.Account != body["account"] || result.Status == "pending" {
			adminFailure(stderr, "cannot confirm login cancellation; inspect the login session")
		}
		return cancelData, cancelCode
	}
	if _, err := fmt.Fprintf(stderr, "Open %s and enter code %s (complete within 15 minutes)\n", begun.URL, begun.Code); err != nil {
		cancelLogin()
		return adminFailure(stderr, "cannot write login instructions")
	}
	for {
		timer := time.NewTimer(5 * time.Second)
		action, op := "status", statusOp
		select {
		case <-ctx.Done():
			timer.Stop()
			action, op = "cancel", cancelOp
		case <-timer.C:
		}
		if action == "cancel" {
			data, code = cancelLogin()
		} else {
			data, code = call(ctx, action, op, sessionBody)
			if ctx.Err() != nil {
				action, op = "cancel", cancelOp
				data, code = cancelLogin()
			}
		}
		if data == nil || code == 3 {
			if action == "status" {
				cancelLogin()
			}
			if rawOutput && data != nil {
				if _, err := stdout.Write(data); err != nil {
					return 1
				}
			}
			return code
		}
		var result struct{ Session, Status, Account string }
		if json.Unmarshal(data, &result) != nil || result.Session != begun.Session || result.Account != body["account"] {
			if action == "status" {
				cancelLogin()
			}
			return adminFailure(stderr, "invalid management response format")
		}
		terminal := result.Status != "pending" && result.Status != "writing"
		if terminal || action == "cancel" {
			if rawOutput {
				if _, err := stdout.Write(data); err != nil {
					return 1
				}
			} else if err := adminTable(stdout, op.ID, data); err != nil {
				return adminFailure(stderr, "cannot write management result")
			}
			if result.Status == "done" {
				return 0
			}
			if action == "cancel" {
				return 4
			}
			return code
		}
	}
}
