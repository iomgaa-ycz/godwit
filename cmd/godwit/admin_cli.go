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
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	adminTimeout  = 150 * time.Second
	adminTokenEnv = "GODWIT_ADMIN_TOKEN" //nolint:gosec
)

var readAdminContract = sync.OnceValues(admincontract.Read)

type secretWriter struct {
	writer io.Writer
	secret string
}

func (w secretWriter) Write(p []byte) (int, error) {
	text := string(p)
	if w.secret != "" {
		text = strings.ReplaceAll(text, w.secret, "[REDACTED]")
	}
	n, err := io.WriteString(w.writer, text)
	if err == nil && n != len(text) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return 0, fmt.Errorf("write management output: %w", err)
	}
	return len(p), nil
}

type adminOptions struct {
	url        string
	json       bool
	fields     map[string]*string
	bools      map[string]*bool
	queries    map[string]string
	credential bool
}

func adminFlags(op admincontract.Operation, stderr io.Writer) (*flag.FlagSet, *adminOptions) {
	opts := &adminOptions{url: os.Getenv("GODWIT_URL"), fields: map[string]*string{}, bools: map[string]*bool{}, queries: map[string]string{}}
	if opts.url == "" {
		opts.url = "http://127.0.0.1:8317"
	}
	fs := flag.NewFlagSet("godwit "+strings.Join(op.CLI.Command, " "), flag.ContinueOnError)

	fs.SetOutput(io.Discard)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "Usage of %s:\n", fs.Name())
		fs.VisitAll(func(f *flag.Flag) { _, _ = fmt.Fprintf(stderr, "  -%s: %s\n", f.Name, f.Usage) })
	}
	for _, p := range op.CLI.Parameters {
		if p.Kind != "flag" {
			continue
		}
		switch p.Name {
		case "url":
			fs.StringVar(&opts.url, p.Name, opts.url, "management service URL (otherwise GODWIT_URL)")
		case "json":
			fs.BoolVar(&opts.json, p.Name, false, "write the raw JSON response")
		case "credential":
			fs.BoolVar(&opts.credential, p.Name, false, "read credential from standard input")
		default:
			if p.QueryParam != "" {
				opts.queries[p.Name] = p.QueryParam
			}
			if p.Format == "boolean" {
				opts.bools[p.Name] = fs.Bool(p.Name, false, p.Format)
				continue
			}
			opts.fields[p.Name] = fs.String(p.Name, "", p.Format)
		}
	}
	return fs, opts
}

func parseAdminArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	usage := fs.Usage
	fs.Usage = func() {}
	defer func() { fs.Usage = usage }()
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" {
			positional = append(positional, args...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			if name == "h" || name == "help" {
				usage()
				return nil, flag.ErrHelp
			}
			return nil, errors.New("unknown parameter")
		}
		part := []string{a}
		isBool := false
		if value, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
			isBool = value.IsBoolFlag()
		}
		if !isBool && !hasValue {
			if len(args) == 0 {
				return nil, fmt.Errorf("missing -%s value", name)
			}
			part = append(part, args[0])
			args = args[1:]
		}
		if fs.Parse(part) != nil {
			return nil, fmt.Errorf("invalid -%s parameter", name)
		}
	}
	return positional, nil
}

func adminCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	key := os.Getenv(adminTokenEnv)
	stdout, stderr = secretWriter{stdout, key}, secretWriter{stderr, key}
	doc, err := readAdminContract()
	if err != nil || adminReasonsError != nil {
		_, _ = io.WriteString(stderr, "godwit: cannot read management contract\n")
		return exitFailure
	}
	importing := len(args) >= 2 && args[0] == "codex" && args[1] == "import"
	if importing {
		op := doc.Paths["/admin/v1/accounts/create"]["post"]
		op.CLI.Command = []string{"codex", "import"}
		op.CLI.Parameters = []admincontract.Parameter{
			{Name: "url", Kind: "flag"},
			{Name: "json", Kind: "flag"},
			{Name: "models", Kind: "flag", Format: "comma-separated name or name=alias"},
			{Name: "auto-models", Kind: "flag", Format: "boolean"},
			{Name: "exclude-models", Kind: "flag", Format: "pattern[,pattern,...]"},
			{Name: "account", Kind: "positional", RequestField: "account"},
			{Name: "auth-file", Kind: "positional", RequestField: "auth-file"},
		}
		doc.Paths = map[string]map[string]admincontract.Operation{"/admin/v1/accounts/create": {"post": op}}
	}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			n := len(op.CLI.Command)
			if op.BrowserOnly || n == 0 || len(args) < n || !slices.Equal(args[:n], op.CLI.Command) {
				continue
			}
			fs, opts := adminFlags(op, stderr)
			positional, err := parseAdminArgs(fs, args[n:])
			if err != nil {
				if errors.Is(err, flag.ErrHelp) {
					return 0
				}
				return usageError(fs, stderr, err.Error())
			}
			call, err := bindAdminCall(op, path, fs, opts, positional)
			if err != nil {
				return usageError(fs, stderr, err.Error())
			}
			body := call.body
			if !strings.HasPrefix(key, store.TokenPrefix) || len(key) < 32 || strings.TrimSpace(key) != key {
				return usageError(fs, stderr, adminTokenEnv+" must hold a "+store.TokenPrefix+" management API token without surrounding whitespace")
			}
			u, err := url.Parse(opts.url)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
				return usageError(fs, stderr, "-url must be an HTTP(S) URL without credentials, query or fragment")
			}
			if importing {
				if err := codexImportBody(fs, opts, body); err != nil {
					return adminFailure(stderr, "cannot read Codex import file or parameters")
				}
			} else if op.ID == "codex_login_start" {
				if err := codexStartBody(fs, opts, body); err != nil {
					return usageError(fs, stderr, err.Error())
				}
			} else if op.ID == "create_account" || op.ID == "update_account" {
				if err := adminAccountBody(ctx, op.ID, fs, opts, body, os.Stdin, stderr); err != nil {
					if errors.Is(err, errAdminCredentialInput) {
						return adminFailure(stderr, err.Error())
					}
					return usageError(fs, stderr, err.Error())
				}
			}
			if op.ID == "codex_login_start" || op.ID == "codex_login_relogin" {
				return codexLoginCLI(ctx, u, doc, op, path[strings.LastIndex(path, "/")+1:], key, body, opts.json, stdout, stderr)
			}
			prefix := strings.TrimRight(u.Path, "/")
			u.Path, u.RawPath, u.RawQuery = prefix+call.path, prefix+call.escapedPath, call.query.Encode()
			return adminRequest(ctx, strings.ToUpper(method), u.String(), op, key, body, opts.json, stdout, stderr)
		}
	}
	return rootUsage(stderr)
}

type adminCall struct {
	path, escapedPath string
	query             url.Values
	body              map[string]any
}

var (
	errAdminMissing    = errors.New("missing parameter")
	errAdminUnexpected = errors.New("unexpected argument")
)

func bindAdminCall(op admincontract.Operation, pattern string, fs *flag.FlagSet, opts *adminOptions, positional []string) (adminCall, error) {
	call := adminCall{query: url.Values{}, body: map[string]any{}}
	paths := map[string]string{}
	for _, p := range op.CLI.Parameters {
		if p.Kind != "positional" {
			continue
		}
		if len(positional) == 0 {
			return adminCall{}, fmt.Errorf("%w %s", errAdminMissing, p.Name)
		}
		value := positional[0]
		positional = positional[1:]
		if p.PathParam == "" {
			call.body[p.RequestField] = value
			continue
		}
		if value == "" {
			return adminCall{}, fmt.Errorf("%w %s", errAdminMissing, p.Name)
		}
		paths[p.PathParam] = value
	}
	if len(positional) != 0 {
		return adminCall{}, errAdminUnexpected
	}
	var plain, escaped []string
	for segment := range strings.SplitSeq(pattern, "/") {
		name, isParam := strings.CutPrefix(segment, "{")
		name, isParam2 := strings.CutSuffix(name, "}")
		if !isParam || !isParam2 {
			plain, escaped = append(plain, segment), append(escaped, segment)
			continue
		}
		value, ok := paths[name]
		if !ok {
			return adminCall{}, fmt.Errorf("%w %s", errAdminMissing, name)
		}
		plain, escaped = append(plain, value), append(escaped, url.PathEscape(value))
	}
	call.path, call.escapedPath = strings.Join(plain, "/"), strings.Join(escaped, "/")
	fs.Visit(func(f *flag.Flag) {
		if name, ok := opts.queries[f.Name]; ok {
			call.query.Set(name, f.Value.String())
		}
	})
	return call, nil
}

func adminExchange(ctx context.Context, method, address string, op admincontract.Operation, key string, body, reflection map[string]any, stderr io.Writer) ([]byte, int) {
	var payload []byte
	if len(body) != 0 {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, adminFailure(stderr, "cannot encode request")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(payload)) //nolint:gosec
	if err != nil {
		return nil, adminFailure(stderr, "cannot construct request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: adminTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req) //nolint:gosec
	if err != nil {
		return nil, adminFailure(stderr, "management connection failed")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 16*1024*1024+1))
	closeErr := response.Body.Close()
	if err != nil || closeErr != nil || len(data) > 16*1024*1024 {
		return nil, adminFailure(stderr, "cannot read management response")
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(data, &value) != nil || value == nil {
		return nil, adminFailure(stderr, "invalid management response format")
	}

	decoder := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	for {
		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, adminFailure(stderr, "invalid management response format")
		}
		if token.Kind() != '"' {
			continue
		}
		text := token.String()
		if key != "" && strings.Contains(text, key) {
			return nil, adminFailure(stderr, "management response reflected the management token")
		}
		kind, length := decoder.StackIndex(decoder.StackDepth())

		if kind == '{' && length%2 == 1 {
			continue
		}
		if !adminResponseIdentifier(op.ID, string(decoder.StackPointer())) && reflectedAccountSecret(text, reflection) {
			return nil, adminFailure(stderr, "management response reflected a credential or proxy")
		}
	}
	if !jsontext.Value(data).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return nil, adminFailure(stderr, "invalid management response format")
	}
	code := 0
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct{ Code, Message string }
		if !adminErrorFields.validObject(value) || json.Unmarshal(value["error"], &failure) != nil || !slices.Contains(adminErrorReasons[response.StatusCode], failure.Code) || !slices.Contains(op.Reasons, failure.Code) || failure.Message == "" {
			return nil, adminFailure(stderr, "invalid management error format")
		}
		_, _ = fmt.Fprintf(stderr, "godwit: %s (HTTP %d)\n", failure.Code, response.StatusCode)
		code = 3
	} else {
		code, err = adminResult(op.ID, value)
		if err != nil {
			return nil, adminFailure(stderr, "invalid management response format")
		}
		if code == 4 {
			message := "godwit: management operation did not succeed; inspect the result before retrying\n"
			if op.ID == "create_account" || op.ID == "update_account" || op.ID == "delete_account" {
				message = "godwit: account operation applied; reload still has failures; inspect the result before retrying\n"
			}
			_, _ = io.WriteString(stderr, message)
		}
	}
	return data, code
}

func adminRequest(ctx context.Context, method, address string, op admincontract.Operation, key string, body map[string]any, rawOutput bool, stdout, stderr io.Writer) int {
	data, code := adminExchange(ctx, method, address, op, key, body, body, stderr)
	if data == nil {
		return code
	}

	if rawOutput {
		if _, err := stdout.Write(data); err != nil {
			return exitFailure
		}
	} else if code != 3 {
		if err := adminTable(stdout, op.ID, data); err != nil {
			return adminFailure(stderr, "cannot write management result")
		}
	}
	return code
}

func adminFailure(stderr io.Writer, message string) int {
	_, _ = io.WriteString(stderr, "godwit: "+message+"\n")
	return exitFailure
}

func adminResult(operation string, value map[string]json.RawMessage) (int, error) {
	if operation == "codex_login_status" || operation == "codex_login_cancel" {
		return codexStatusResult(value)
	}
	fields, ok := adminResponseFields[operation]
	if operation == "capabilities" && len(value) == 1 && bytes.Equal(bytes.TrimSpace(value["initialized"]), []byte("false")) {
		return 0, nil
	}
	if ok && operation == "calls_stats" {
		return adminStatsResult(fields, value)
	}
	if !ok || !fields.validObject(value) {
		return 1, errors.New("invalid management response fields")
	}
	switch operation {
	case "refresh_models":
		var result string
		if json.Unmarshal(value["result"], &result) != nil {
			return 1, errors.New("invalid model list refresh result")
		}
		if result != "succeeded" {
			return 4, nil
		}
	case "restore":
		var result string
		if json.Unmarshal(value["result"], &result) != nil {
			return 1, errors.New("invalid restoration result")
		}
		if result != "restored" {
			if !bytes.Equal(bytes.TrimSpace(value["quota"]), []byte("null")) {
				return 1, errors.New("quota without restoration")
			}
			return 4, nil
		}
	case "create_account", "update_account", "delete_account":
		var nested map[string]json.RawMessage
		if json.Unmarshal(value["reload"], &nested) != nil {
			return 1, errors.New("invalid write reload")
		}
		return adminResult("reload", nested)
	case "reload":
		var results []struct{ Result string }
		var watchErrors []string
		if json.Unmarshal(value["results"], &results) != nil || json.Unmarshal(value["watch_errors"], &watchErrors) != nil {
			return 1, errors.New("invalid reload result")
		}
		if len(watchErrors) != 0 || slices.ContainsFunc(results, func(r struct{ Result string }) bool { return r.Result != "applied" }) {
			return 4, nil
		}
	}
	return 0, nil
}

func adminTable(out io.Writer, operation string, data []byte) error {
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return fmt.Errorf("decode management table: %w", err)
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	write := func(format string, args ...any) error {
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return fmt.Errorf("write table row: %w", err)
		}
		return nil
	}
	var headers, fields []string
	var entries []any
	if _, ok := body["error"]; ok {
		operation = "error"
	}
	switch operation {
	case "accounts":
		headers, fields = []string{"ID", "ADAPTER", "MODELS", "COOLDOWN", "LOCKED", "BREAKER", "ADMISSION ACTIVE", "ADMISSION QUEUED", "BALANCES"}, []string{"id", "adapter", "models", "cooldown_until", "credential_locked", "breaker", "admission.active", "admission.queued", "balances"}
		entries, _ = body["accounts"].([]any)
	case "calls":
		headers, fields = []string{"ID", "STARTED", "PROJECT", "MODEL", "OUTCOME", "SEGMENT", "ATTEMPTS", "DURATION"}, []string{"id", "started_at", "project", "model", "outcome", "segment", "attempts", "duration_ms"}
		entries, _ = body["rows"].([]any)
	case "events":
		headers, fields = []string{"ID", "KIND", "STARTED", "ENDED", "ACCOUNTS", "MODELS", "CALLS", "RECOVERY"}, []string{"id", "kind", "started_at", "ended_at", "accounts", "models", "affected_calls", "recovery"}
		entries, _ = body["events"].([]any)
	case "counters":
		headers, fields = []string{"SLOT", "PLUGIN", "EVENT", "COUNT"}, []string{"slot", "plugin", "event", "count"}
		entries, _ = body["counters"].([]any)
	case "plugins":
		headers, fields = []string{"SLOT", "ON_PATH", "PLUGIN", "BUILTIN", "ENABLED"}, []string{"slot", "on_path", "id", "builtin", "enabled"}
		slots, _ := body["slots"].([]any)
		for _, value := range slots {
			slot, _ := value.(map[string]any)
			list, _ := slot["plugins"].([]any)
			for _, item := range list {
				if row, ok := item.(map[string]any); ok {
					row["slot"], row["on_path"] = slot["slot"], slot["on_path"]
					entries = append(entries, row)
				}
			}
		}
	case "my_tokens":
		headers, fields = []string{"ID", "PREFIX", "NAME", "PERMISSIONS", "CREATED", "EXPIRES", "STATUS"}, []string{"id", "prefix", "name", "permissions", "created_at", "expires_at", "status"}
		entries, _ = body["tokens"].([]any)
	case "reload":
		headers, fields = []string{"SOURCE", "RESULT", "REASON"}, []string{"source", "result", "reason"}
		entries, _ = body["results"].([]any)
	default:
		headers = []string{"FIELD", "VALUE"}
		keys := make([]string, 0, len(body))
		for key := range body {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			entries = append(entries, map[string]any{"FIELD": key, "VALUE": body[key]})
		}
		fields = headers
	}
	if err := write("%s\n", strings.Join(headers, "\t")); err != nil {
		return err
	}
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		cells := make([]string, len(fields))
		for i, field := range fields {
			cell := row[field]
			if group, name, nested := strings.Cut(field, "."); nested {
				inner, _ := row[group].(map[string]any)
				cell = inner[name]
			}
			if operation == "accounts" && field == "balances" {
				var amounts []string
				q, _ := row["quota"].(map[string]any)
				balances, _ := q["balances"].([]any)
				for _, value := range balances {
					b, _ := value.(map[string]any)
					currency, _ := b["currency"].(string)
					total, _ := b["total"].(string)
					amounts = append(amounts, currency+" "+total)
				}
				cell = strings.Join(amounts, ", ")
			}
			if operation == "calls" && field == "outcome" && cell == nil {
				continue
			}
			b, err := json.Marshal(cell)
			if err != nil {
				return fmt.Errorf("encode table cell: %w", err)
			}
			cells[i] = string(b)
		}
		if err := write("%s\n", strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	if tail, ok := map[string]string{"reload": "watch_errors", "events": "partial"}[operation]; ok {
		encoded, err := json.Marshal(body[tail])
		if err != nil {
			return fmt.Errorf("encode %s: %w", tail, err)
		}
		if err := write("%s\t%s\n", tail, encoded); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("flush management table: %w", err)
	}
	return nil
}
