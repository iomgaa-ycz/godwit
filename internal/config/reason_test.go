package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const reasonMarker = "ZQX7"

func TestReasonOfEveryVocabularyPhraseFromRealFiles(t *testing.T) {
	dir := t.TempDir()
	base := "listen: 127.0.0.1:0\ndata_dir: " + dir + "\n"
	for name, tc := range map[string]struct{ body, reason string }{
		"no document":         {"# " + reasonMarker + "\n", "no YAML document"},
		"two documents":       {base + "---\n" + reasonMarker + ": 1\n", "more than one YAML document"},
		"syntax":              {base + "records: [" + reasonMarker + "\n", "YAML syntax error"},
		"unknown field":       {base + reasonMarker + ": 1\n", "unknown field (line 3)"},
		"wrong type":          {base + "allow_direct_keys: " + reasonMarker + "\n", "wrong value type (line 3)"},
		"duplicate key":       {base + "proxy: direct\nproxy: " + reasonMarker + "\n", "duplicate key (line 4)"},
		"plugin entry":        {base + "plugins:\n  -\n", "plugin entry is empty (line 4)"},
		"plugin config":       {base + "plugins:\n  - id: p\n    config:\n      k: !" + reasonMarker + " v\n", "plugin config is invalid"},
		"model entry":         {base + "models:\n  m:\n    fallback: [~]\n", "model list entry is empty"},
		"model table":         {base + "models:\n  " + reasonMarker + ":\n    strategy: \"\"\n", "model table is invalid"},
		"policy table":        {base + "policies:\n  " + reasonMarker + ":\n    base: " + reasonMarker + "\n    retry_budget: -1\n", "policy table is invalid"},
		"records":             {base + "records:\n  detail_limit: 4\n  " + reasonMarker + ": 1\n", "records is invalid (line 5)"},
		"records mapping":     {base + "records: " + reasonMarker + "\n", "records is invalid (line 3)"},
		"trusted proxies":     {base + "admin:\n  state_dir: " + dir + "\n  trusted_proxies: [" + reasonMarker + "]\n", "admin.trusted_proxies is invalid (line 5)"},
		"secret env removed":  {base + "admin:\n  secret_env: " + reasonMarker + "\n", "admin.secret_env has been removed"},
		"admin state dir req": {base + "admin: {}\n", "admin.state_dir is required"},
		"admin bare null":     {base + "admin:\n", "admin.state_dir is required"},
		"admin state dir bad": {base + "admin:\n  state_dir: " + filepath.Join(dir, reasonMarker) + "\n", "admin.state_dir is invalid"},
		"proxy":               {base + "proxy: \"http://user:" + reasonMarker + "@bad host:3128\"\n", "proxy is invalid"},
		"listen":              {"listen: " + reasonMarker + "\ndata_dir: " + dir + "\n", "listen is invalid"},
		"data dir needed":     {"listen: 127.0.0.1:0\ndata_dir: \"\"\n", "data_dir is required"},
		"data dir missing":    {"listen: 127.0.0.1:0\ndata_dir: " + filepath.Join(dir, reasonMarker) + "\n", "data_dir is invalid"},
		"data dir user form":  {"listen: 127.0.0.1:0\ndata_dir: \"~" + reasonMarker + "\"\n", "data_dir is invalid"},
		"shutdown wait":       {base + "shutdown_wait: " + reasonMarker + "\n", "shutdown_wait is invalid"},

		"events_unknown_key":     {base + "events:\n  " + reasonMarker + ": 1\n", "events is invalid (line 4)"},
		"events_forged_line_key": {base + "events:\n  \"" + reasonMarker + " (line 99)\": 1\n", "events is invalid (line 4)"},
		"projects null":          {base + "projects:\n", "projects is invalid (line 3)"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, "c.yaml")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil {
				t.Fatal("the file loaded")
			}
			if got := Reason(err); got != tc.reason {
				t.Fatalf("reason %q, want %q", got, tc.reason)
			}
			if strings.Contains(Reason(err), reasonMarker) || strings.Contains(Reason(err), dir) {
				t.Fatalf("reason %q carries file content", Reason(err))
			}
			if !strings.Contains(err.Error(), "config file "+path+": ") {
				t.Fatalf("the error text lost its path prefix: %q", err)
			}
		})
	}
}

func TestReasonOfAnUntypedErrorIsTheFallback(t *testing.T) {
	for name, err := range map[string]error{
		"plain":          errors.New("something " + reasonMarker),
		"forged line":    errors.New("records: unknown field \"x (line 99)\" (line 5)"),
		"forged decode":  errors.New("decode: yaml: line 9: " + reasonMarker),
		"wrapped plain":  fmt.Errorf("config file x: %w", errors.New(reasonMarker)),
		"long":           errors.New(strings.Repeat("字", 600)),
		"nil type error": &yaml.TypeError{},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Reason(err); got != ReasonFallback {
				t.Fatalf("reason %q, want %q", got, ReasonFallback)
			}
		})
	}
}

func TestTypeErrorReasonCoversEveryShape(t *testing.T) {
	for name, tc := range map[string]struct {
		errors []string
		reason string
	}{
		"no entries":      {nil, ReasonFallback},
		"no line":         {[]string{"field " + reasonMarker + " not found in type x"}, ReasonFallback},
		"unknown field":   {[]string{"line 7: field " + reasonMarker + " not found in type x"}, "unknown field (line 7)"},
		"wrong type":      {[]string{"line 8: cannot unmarshal !!str `" + reasonMarker + "` into int"}, "wrong value type (line 8)"},
		"duplicate key":   {[]string{"line 9: mapping key \"" + reasonMarker + "\" already defined at line 2"}, "duplicate key (line 9)"},
		"other message":   {[]string{"line 3: field " + reasonMarker + " already set in type x"}, ReasonFallback},
		"first one wins":  {[]string{"line 4: cannot unmarshal !!str `x` into int", "line 2: field y not found in type x"}, "wrong value type (line 4)"},
		"line too long":   {[]string{"line 12345678901: field y not found in type x"}, ReasonFallback},
		"forged in field": {[]string{"line 5: field line 99: x not found in type y"}, "unknown field (line 5)"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := typeErrorReason(&yaml.TypeError{Errors: tc.errors}); got != tc.reason {
				t.Fatalf("reason %q, want %q", got, tc.reason)
			}
		})
	}
}

func TestReasonVocabularyIsListedInTheContract(t *testing.T) {
	spec, err := os.ReadFile(filepath.Join("..", "..", "api", "admin", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(spec)), " ")
	for _, phrase := range []string{
		ReasonFallback, ReasonAccountFile, ErrRestartRequired.Error(),
		reasonNoDocument, reasonManyDocuments, reasonSyntax, reasonUnknownField, reasonWrongType, reasonDuplicateKey,
		reasonPluginEntry, reasonPluginConfig, reasonModelEntry, reasonModelTable, reasonPolicyTable, reasonRecords, reasonEvents, reasonProjects,
		reasonTrustedProxy, reasonSecretEnvRemoved, reasonAdminStateDirNeeded, reasonAdminStateDir, reasonProxy, reasonListen, reasonDataDirNeeded, reasonDataDir, reasonShutdownWait,
	} {
		if !strings.Contains(text, "`"+phrase+"`") {
			t.Errorf("the contract does not list %q", phrase)
		}
	}
}

func TestIsReadFailureSeparatesFileReadsFromValidation(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	_, err := Load(missing)
	if err == nil || !IsReadFailure(err) {
		t.Fatalf("a missing main file: %v", err)
	}
	if _, err = LoadForReload(missing, dir); err == nil || !IsReadFailure(err) {
		t.Fatalf("a missing main file on reload: %v", err)
	}
	gone := filepath.Join(dir, reasonMarker)
	path := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:0\ndata_dir: "+gone+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(path)
	if err == nil || IsReadFailure(err) || Reason(err) != "data_dir is invalid" {
		t.Fatalf("a data_dir that is not there is a validation failure: %v", err)
	}
	if !strings.Contains(err.Error(), gone) {
		t.Fatalf("the error text itself keeps the directory for the caller that wants it: %q", err)
	}
	if IsReadFailure(errors.New("plain")) {
		t.Fatal("an error without a file system cause is not a read failure")
	}
}

func TestLoadAccountsNamesTheFileOfAnInvalidAccount(t *testing.T) {
	dir := t.TempDir()
	accounts := filepath.Join(dir, AccountsDir)
	if err := os.Mkdir(accounts, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := AccountPath(dir, "bad")
	for name, body := range map[string]string{
		"syntax":  `{"` + reasonMarker + `":`,
		"unknown": `{"` + reasonMarker + `":1}`,
		"type":    `{"max_rpm":"` + reasonMarker + `"}`,
		"models":  `{"models":["` + reasonMarker + `","` + reasonMarker + `"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(bad, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, err := LoadAccounts(dir, slog.New(slog.DiscardHandler))
			var invalid *InvalidAccountFileError
			if !errors.As(err, &invalid) || invalid.Path != bad {
				t.Fatalf("error %v, want an invalid account file at %s", err, bad)
			}
			if _, _, err := ReadAccount(bad); !errors.As(err, &invalid) || invalid.Path != bad {
				t.Fatalf("ReadAccount error %v", err)
			}
		})
	}
	if err := os.WriteFile(bad, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var invalid *InvalidAccountFileError
	if _, _, err := LoadAccounts(dir, slog.New(slog.DiscardHandler)); !errors.Is(err, ErrEmptyAccountFile) || errors.As(err, &invalid) {
		t.Fatalf("an empty account file keeps its own error: %v", err)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(accounts); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadAccounts(dir, slog.New(slog.DiscardHandler)); err == nil || errors.As(err, &invalid) {
		t.Fatalf("a missing accounts directory is an I/O failure: %v", err)
	}
}
