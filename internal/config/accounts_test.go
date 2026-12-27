package config

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const acctMin = `{"adapter":"some-adapter","models":["m"]}`

const acctKey = "sk-test-not-a-real-key"

func acctDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, AccountsDir), 0o750); err != nil {
		t.Fatal(err)
	}
	return d
}

func acctPut(t *testing.T, dataDir, name, content string) string {
	t.Helper()
	p := filepath.Join(dataDir, AccountsDir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func acctLoadErr(t *testing.T, dataDir string) error {
	t.Helper()
	_, _, err := LoadAccounts(dataDir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("LoadAccounts succeeded, want an error")
	}
	return err
}

func acctWantIn(t *testing.T, err error, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q lacks %q", err, s)
		}
	}
}

func TestAcctLoadOrderAndFields(t *testing.T) {
	dir := acctDir(t)
	acctPut(t, dir, "b.json", `{"adapter":"other-adapter","models":["m3"],"template":true,"settings":{}}`)
	pa := acctPut(t, dir, "a.json", "{\n \"adapter\": \"some-adapter\",\n \"models\": [\"m1\", \"m2\"],\n"+
		" \"credential\": \""+acctKey+"\",\n"+
		" \"settings\": {\"base_url\":  \"https://api.example.com/v1\",\n  \"n\": [1, 2]}\n}\n")
	if got := AccountPath(dir, "a"); got != pa {
		t.Errorf("AccountPath = %q, want %q", got, pa)
	}

	accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 2 {
		t.Fatalf("got %d accounts, want 2", len(accts))
	}
	a, b := accts[0], accts[1]
	if a.ID != "a" || b.ID != "b" {
		t.Errorf("IDs = %q, %q, want a, b (file-name order)", a.ID, b.ID)
	}
	if a.Adapter != "some-adapter" || !slices.Equal(a.Models, []string{"m1", "m2"}) || a.Template {
		t.Errorf("account a = %+v", a)
	}
	if string(a.Credential.Reveal()) != acctKey {
		t.Errorf("credential of a does not read back as the file's value")
	}
	wantSettings := "{\"base_url\":  \"https://api.example.com/v1\",\n  \"n\": [1, 2]}"
	if string(a.Settings) != wantSettings {
		t.Errorf("settings of a = %q, want %q", a.Settings, wantSettings)
	}
	if b.Adapter != "other-adapter" || !slices.Equal(b.Models, []string{"m3"}) || !b.Template {
		t.Errorf("account b = %+v", b)
	}
	if b.Credential != (contract.Credential{}) {
		t.Errorf("b has no credential in its file, want the zero Credential")
	}
	if string(b.Settings) != "{}" {
		t.Errorf("settings of b = %q, want {}", b.Settings)
	}
}

func TestAcctSkippedEntries(t *testing.T) {
	dir := acctDir(t)
	accDir := filepath.Join(dir, AccountsDir)
	acctPut(t, dir, "ok.json", acctMin)
	for _, n := range []string{"README.md", ".a.json", ".#b.json", ".json", "A.JSON"} {
		acctPut(t, dir, n, "{ not an account")
	}
	if err := os.Symlink(filepath.Join(dir, "nowhere"), filepath.Join(accDir, "dangling.txt")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"sub", "sub.json"} {
		if err := os.Mkdir(filepath.Join(accDir, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	acctPut(t, dir, "sub/c.json", acctMin)

	var buf bytes.Buffer
	accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 1 || accts[0].ID != "ok" {
		t.Fatalf("accounts = %+v, want only ok (sub/c.json must not be read)", accts)
	}

	want := map[string]string{
		"README.md": "not an account file", "A.JSON": "not an account file", "dangling.txt": "not an account file",
		"sub":     "not an account file",
		".a.json": "hidden", ".#b.json": "hidden", ".json": "hidden",
		"sub.json": "directory",
	}
	got := map[string]string{}
	dec := json.NewDecoder(&buf)
	for dec.More() {
		var rec struct {
			Level  string `json:"level"`
			Dir    string `json:"dir"`
			Name   string `json:"name"`
			Reason string `json:"reason"`
		}
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		if rec.Level != "INFO" || rec.Dir != accDir {
			t.Errorf("record %+v: want level INFO and dir %q", rec, accDir)
		}
		got[rec.Name] = rec.Reason
	}
	if !slices.Equal(slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))) {
		t.Fatalf("logged names %v, want %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
	for name, word := range want {
		if !strings.Contains(got[name], word) {
			t.Errorf("reason for %q is %q, want it to say %q", name, got[name], word)
		}
	}

	for name, reason := range got {
		_, _, err := ReadAccount(filepath.Join(accDir, name))
		if !errors.Is(err, ErrNotAccountFile) || !strings.Contains(err.Error(), reason) {
			t.Errorf("ReadAccount(%q) = %v, want an ErrNotAccountFile with the reason %q", name, err, reason)
		}
	}
}

func TestAcctDanglingJSONLinkIsAnError(t *testing.T) {
	dir := acctDir(t)
	acctPut(t, dir, "ok.json", acctMin)
	link := filepath.Join(dir, AccountsDir, "gone.json")
	if err := os.Symlink(filepath.Join(dir, "nowhere"), link); err != nil {
		t.Fatal(err)
	}
	acctWantIn(t, acctLoadErr(t, dir), link)
}

func TestAcctUnknownFieldsAreRefused(t *testing.T) {
	for _, c := range []struct{ field, body string }{
		{"proxy_url", `{"adapter":"some-adapter","models":["m"],"proxy_url":"direct"}`},
		{"credentail", `{"adapter":"some-adapter","models":["m"],"credentail":"x"}`},
		{"enabled", `{"adapter":"some-adapter","models":["m"],"enabled":false}`},
	} {
		t.Run(c.field, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "x.json", c.body)
			acctWantIn(t, acctLoadErr(t, dir), p, c.field)
		})
	}
}

func TestAcctMalformedFiles(t *testing.T) {
	for _, c := range []struct{ name, body, word string }{
		{"not json", "not json", ""},
		{"truncated", `{"adapter":"some-adapter"`, ""},
		{"wrong type", `{"adapter":"some-adapter","models":"m"}`, "models"},
		{"empty", "", "empty"},
		{"only white space", " \n", "empty"},
		{"second object", acctMin + `{}`, "after"},
		{"trailing text", acctMin + "\nx", "after"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "x.json", c.body)
			acctWantIn(t, acctLoadErr(t, dir), p, c.word)
		})
	}
}

func TestAcctIDRule(t *testing.T) {
	for _, name := range []string{"a b.json", "账号.json", "a+b.json"} {
		t.Run(name, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, name, acctMin)
			acctWantIn(t, acctLoadErr(t, dir), p, "ID")
		})
	}
	dir := acctDir(t)
	acctPut(t, dir, "a.b-c_1.json", acctMin)
	accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 1 || accts[0].ID != "a.b-c_1" {
		t.Errorf("accounts = %+v, want one with ID a.b-c_1", accts)
	}
}

func TestAcctCredentialWhitespaceAndNoLeak(t *testing.T) {
	body := func(cred, extra string) string {
		return `{"credential":"` + cred + `"` + extra + `,"adapter":"some-adapter","models":["m"]}`
	}
	for _, c := range []struct{ name, body, word string }{
		{"trailing newline", body(acctKey+`\n`, ""), "credential"},
		{"leading space", body(" "+acctKey, ""), "credential"},
		{"trailing tab", body(acctKey+`\t`, ""), "credential"},
		{"unknown field", body(acctKey, `,"proxy_url":"direct"`), "proxy_url"},
		{"wrong type", body(acctKey, `,"template":"yes"`), "template"},
		{"second object", body(acctKey, "") + "{}", "after"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "x.json", c.body)
			err := acctLoadErr(t, dir)
			acctWantIn(t, err, p, c.word)
			if strings.Contains(err.Error(), acctKey) {
				t.Errorf("error holds the key: %q", err)
			}
		})
	}
}

func TestAcctDuplicateKeys(t *testing.T) {
	const other = "sk-test-other-fake-key"
	for _, c := range []struct{ name, body, word string }{
		{"credential twice", `{"credential":"` + acctKey + `","adapter":"some-adapter","models":["m"],"credential":"` + other + `"}`, "credential"},
		{"inside settings", `{"adapter":"some-adapter","models":["m"],"settings":{"n":{"base_url":"x","base_url":"y"}}}`, "base_url"},

		{"credential with a lone surrogate", `{"credential":"` + acctKey + `\ud800XYZ","adapter":"some-adapter","models":["m"],"template":true,"template":false}`, "template"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := acctDir(t)
			p := acctPut(t, dir, "x.json", c.body)
			err := acctLoadErr(t, dir)
			acctWantIn(t, err, p, c.word, "duplicate")
			for _, leak := range []string{acctKey, other, "XYZ"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error holds %q: %q", leak, err)
				}
			}
		})
	}
}

func TestAcctDirectoryMissingOrEmpty(t *testing.T) {
	missing := t.TempDir()
	acctWantIn(t, acctLoadErr(t, missing), filepath.Join(missing, AccountsDir))

	notDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(notDir, AccountsDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	acctWantIn(t, acctLoadErr(t, notDir), filepath.Join(notDir, AccountsDir))

	for name, files := range map[string][]string{"empty": nil, "ignored entries": {"README.md", ".hidden.json", "upper.JSON"}} {
		t.Run(name, func(t *testing.T) {
			dir := acctDir(t)
			for _, f := range files {
				acctPut(t, dir, f, "x")
			}
			if err := os.Mkdir(filepath.Join(dir, AccountsDir, "sub.json"), 0o700); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			accts, hashes, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(&logs, nil)))
			if err != nil || len(accts) != 0 || len(hashes) != 0 {
				t.Fatalf("LoadAccounts: %d accounts, %d hashes, %v", len(accts), len(hashes), err)
			}
			for _, want := range []string{`"level":"WARN"`, `"msg":"no accounts loaded"`, filepath.Join(dir, AccountsDir)} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log lacks %q: %s", want, &logs)
				}
			}
		})
	}
}

const (
	acctMinHash   = "100f16fecac986262a7883f8e5561f39ae843e619eef6572d8e61cae3eb20f33"
	acctOtherBody = `{"adapter":"other-adapter","models":["m3"],"template":true,"settings":{}}`
	acctOtherHash = "2ce8b4db86aa83a695e7b66336af56f98f4cf90acf2ac659b964e6fd97c6a815"
)

func TestAcctHashesAreOfTheBytes(t *testing.T) {
	dir := acctDir(t)
	pa := acctPut(t, dir, "a.json", acctMin)
	pb := acctPut(t, dir, "b.json", acctOtherBody)
	acctPut(t, dir, "README.md", "x")
	acctPut(t, dir, ".c.json", acctMin)

	accts, hashes, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"a": acctMinHash, "b": acctOtherHash}; !maps.Equal(hashes, want) {
		t.Errorf("hashes = %v, want %v (nothing for the skipped entries)", hashes, want)
	}
	for i, p := range []string{pa, pb} {
		a, hash, err := ReadAccount(p)
		if err != nil {
			t.Fatal(err)
		}
		if hash != hashes[a.ID] {
			t.Errorf("ReadAccount(%s) hash = %s, LoadAccounts gave %s", p, hash, hashes[a.ID])
		}
		if a.ID != accts[i].ID || a.Adapter != accts[i].Adapter || !slices.Equal(a.Models, accts[i].Models) ||
			a.Template != accts[i].Template || string(a.Settings) != string(accts[i].Settings) {
			t.Errorf("ReadAccount(%s) = %+v, LoadAccounts gave %+v", p, a, accts[i])
		}
	}

	acctPut(t, dir, "a.json", acctMin+"\n")
	_, hash, err := ReadAccount(pa)
	if err != nil {
		t.Fatal(err)
	}
	if hash == acctMinHash {
		t.Errorf("the hash did not change when the bytes did")
	}
}

func TestAcctReadAccountRefusesWhatLoadAccountsRefuses(t *testing.T) {
	const other = "sk-test-other-fake-key"
	for _, c := range []struct {
		name, file, body string
		empty            bool
	}{
		{name: "not json", body: "not json"},
		{name: "truncated", body: `{"adapter":"some-adapter"`},
		{name: "wrong type", body: `{"adapter":"some-adapter","models":"m"}`},
		{name: "unknown field", body: `{"adapter":"some-adapter","models":["m"],"proxy_url":"direct"}`},
		{name: "second object", body: acctMin + `{}`},
		{name: "credential with white space", body: `{"credential":"` + acctKey + `\n","adapter":"some-adapter","models":["m"]}`},
		{name: "repeated key", body: `{"credential":"` + acctKey + `","adapter":"some-adapter","models":["m"],"credential":"` + other + `"}`},
		{name: "ID rule", file: "a b.json", body: acctMin},
		{name: "no bytes", empty: true},
		{name: "white space only", body: " \n", empty: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := acctDir(t)
			file := cmp.Or(c.file, "x.json")
			p := acctPut(t, dir, file, c.body)

			_, hash, errR := ReadAccount(p)
			errL := acctLoadErr(t, dir)
			if errR == nil || errR.Error() != errL.Error() {
				t.Errorf("ReadAccount error %v, LoadAccounts error %v, want the same", errR, errL)
			}
			if hash != "" {
				t.Errorf("ReadAccount gave the hash %q with an error", hash)
			}
			if errors.Is(errR, ErrEmptyAccountFile) != c.empty || errors.Is(errL, ErrEmptyAccountFile) != c.empty {
				t.Errorf("ErrEmptyAccountFile: ReadAccount %v, LoadAccounts %v, want %v",
					errors.Is(errR, ErrEmptyAccountFile), errors.Is(errL, ErrEmptyAccountFile), c.empty)
			}
			if errors.Is(errR, ErrNotAccountFile) {
				t.Errorf("a file that is refused for what is in it is no ErrNotAccountFile: %v", errR)
			}
			for _, leak := range []string{acctKey, other} {
				if strings.Contains(errR.Error(), leak) {
					t.Errorf("error holds a key: %q", errR)
				}
			}
		})
	}
}

func TestAcctReadAccountOfAMissingFile(t *testing.T) {
	p := filepath.Join(acctDir(t), AccountsDir, "gone.json")
	_, _, err := ReadAccount(p)
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotAccountFile) || !strings.Contains(err.Error(), p) {
		t.Errorf("ReadAccount(%s) = %v, want fs.ErrNotExist naming the file", p, err)
	}
}

func TestAcctAccountID(t *testing.T) {
	tests := []struct {
		name   string
		wantID string
		wantOK bool
	}{
		{"a.json", "a", true},
		{"a.b.json", "a.b", true},
		{".a.json", "", false},
		{".json", "", false},
		{"a.JSON", "", false},
		{"a.json.tmp", "", false},
		{"README.md", "", false},
	}
	for _, tt := range tests {
		if id, ok := AccountID(tt.name); id != tt.wantID || ok != tt.wantOK {
			t.Errorf("AccountID(%q) = %q, %v; want %q, %v", tt.name, id, ok, tt.wantID, tt.wantOK)
		}
	}
}

func TestAcctAdmissionLimitsAreRead(t *testing.T) {
	const (
		all0 = `"max_concurrency":0,"queue_limit":0,"queue_wait":0,"max_rpm":0`
		some = `"max_concurrency":4,"queue_limit":8,"queue_wait":30,"max_rpm":60`
		top  = `"max_concurrency":1000,"queue_limit":10000,"queue_wait":3600,"max_rpm":10000`
	)
	tests := []struct {
		name, limits string
		want         admission.Limits
	}{
		{"not written", "", admission.Limits{}},
		{"all 0", all0, admission.Limits{}},
		{"one written", `"max_rpm":60`, admission.Limits{MaxRPM: 60}},

		{"typical", some, admission.Limits{MaxConcurrency: 4, QueueLimit: 8, QueueWait: 30 * time.Second, MaxRPM: 60}},
		{"the ceilings", top, admission.Limits{MaxConcurrency: 1000, QueueLimit: 10000, QueueWait: time.Hour, MaxRPM: 10000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := acctDir(t)
			body := `{"adapter":"some-adapter","models":["m"],"credential":"` + acctKey + `"`
			if tt.limits != "" {
				body += "," + tt.limits
			}
			p := acctPut(t, dir, "x.json", body+"}")
			accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if accts[0].Limits != tt.want {
				t.Errorf("LoadAccounts: limits %+v, want %+v", accts[0].Limits, tt.want)
			}
			if a, _, err := ReadAccount(p); err != nil || a.Limits != tt.want {
				t.Errorf("ReadAccount: limits %+v, error %v, want %+v", a.Limits, err, tt.want)
			}
		})
	}
}

func TestAcctAdmissionLimitsAreChecked(t *testing.T) {
	fields := []struct {
		name    string
		ceiling int
	}{{"max_concurrency", 1000}, {"queue_limit", 10000}, {"queue_wait", 3600}, {"max_rpm", 10000}}
	for _, f := range fields {
		for _, c := range []struct {
			what  string
			value string
		}{
			{"negative", "-1"},
			{"above the ceiling", fmt.Sprint(f.ceiling + 1)},
			{"far above", "9223372036854775807"},
			{"not a whole number", "1.5"},
			{"a string", `"5"`},
		} {
			t.Run(f.name+" "+c.what, func(t *testing.T) {
				dir := acctDir(t)
				p := acctPut(t, dir, "x.json", `{"credential":"`+acctKey+`","adapter":"some-adapter","models":["m"],"`+f.name+`":`+c.value+`}`)
				err := acctLoadErr(t, dir)
				acctWantIn(t, err, p, f.name)
				if strings.Contains(err.Error(), acctKey) {
					t.Errorf("error holds the key: %q", err)
				}
				if _, _, rerr := ReadAccount(p); rerr == nil || rerr.Error() != err.Error() {
					t.Errorf("ReadAccount error %v, LoadAccounts error %v, want the same", rerr, err)
				}
			})
		}
	}
}

func TestAcctTemplateRefusesAdmissionLimits(t *testing.T) {
	for _, f := range []string{"max_concurrency", "queue_limit", "queue_wait", "max_rpm"} {
		for _, v := range []string{"0", "3"} {
			t.Run(f+"="+v, func(t *testing.T) {
				dir := acctDir(t)
				p := acctPut(t, dir, "t.json", `{"adapter":"some-adapter","models":["m"],"template":true,"`+f+`":`+v+`}`)
				acctWantIn(t, acctLoadErr(t, dir), p, f, "template")
			})
		}
	}
	dir := acctDir(t)
	acctPut(t, dir, "t.json", `{"adapter":"some-adapter","models":["m"],"template":true}`)
	accts, _, err := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil || !accts[0].Template || accts[0].Limits != (admission.Limits{}) {
		t.Errorf("a template account without limits: %+v, %v", accts, err)
	}
}
