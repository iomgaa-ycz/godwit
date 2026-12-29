package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

func syntheticOperation() admincontract.Operation {
	return admincontract.Operation{CLI: admincontract.Command{Parameters: []admincontract.Parameter{
		{Name: "id", Kind: "positional", Format: "string", PathParam: "id"},
		{Name: "sub", Kind: "positional", Format: "string", PathParam: "sub"},
		{Name: "limit", Kind: "flag", Format: "integer", QueryParam: "limit"},
		{Name: "state", Kind: "flag", Format: "string", QueryParam: "state"},
	}}}
}

func bindSynthetic(t *testing.T, args ...string) (adminCall, error) {
	t.Helper()
	op := syntheticOperation()
	fs, opts := adminFlags(op, io.Discard)
	positional, err := parseAdminArgs(fs, args)
	if err != nil {
		t.Fatal(err)
	}
	return bindAdminCall(op, "/admin/v1/things/{id}/parts/{sub}", fs, opts, positional)
}

func TestBindAdminCallEscapesPathParameters(t *testing.T) {
	for value, want := range map[string]string{
		"a/b":   "a%2Fb",
		"a%b":   "a%25b",
		"a?b":   "a%3Fb",
		"a#b":   "a%23b",
		"a b":   "a%20b",
		"a@b":   "a@b",
		"a:b":   "a:b",
		"..":    "..",
		"plain": "plain",
	} {
		call, err := bindSynthetic(t, value, "s")
		if err != nil {
			t.Fatal(err)
		}
		if call.escapedPath != "/admin/v1/things/"+want+"/parts/s" || call.path != "/admin/v1/things/"+value+"/parts/s" {
			t.Fatalf("%q: path %q escaped %q", value, call.path, call.escapedPath)
		}
		if len(call.body) != 0 || len(call.query) != 0 {
			t.Fatal("unexpected body or query")
		}
	}
}

func TestBindAdminCallPlaceholderTextInValueIsNotSubstituted(t *testing.T) {
	call, err := bindSynthetic(t, "{sub}", "x")
	if err != nil {
		t.Fatal(err)
	}
	if call.escapedPath != "/admin/v1/things/%7Bsub%7D/parts/x" {
		t.Fatal(call.escapedPath)
	}
}

func TestBindAdminCallPositionalErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"a"}, {"", "s"}, {"a", ""}} {
		if _, err := bindSynthetic(t, args...); !errors.Is(err, errAdminMissing) {
			t.Fatalf("%q: %v", args, err)
		}
	}
	if _, err := bindSynthetic(t, "a", "s", "extra"); !errors.Is(err, errAdminUnexpected) {
		t.Fatal("extra positional accepted")
	}
}

func TestBindAdminCallSendsOnlyGivenQueryFlags(t *testing.T) {
	call, err := bindSynthetic(t, "-limit", "5", "a", "s")
	if err != nil {
		t.Fatal(err)
	}
	if call.query.Encode() != "limit=5" {
		t.Fatal(call.query.Encode())
	}
	call, err = bindSynthetic(t, "a", "s", "-state", "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(call.query["state"], []string{""}) || call.query.Has("limit") {
		t.Fatal(call.query)
	}
	call, err = bindSynthetic(t, "a", "s")
	if err != nil || len(call.query) != 0 {
		t.Fatal("query flags sent without being given", err)
	}
}

func TestProjectNamesWithSlashesAreOneSegment(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for want, args := range map[string][]string{
		"/admin/v1/projects/lab%2Feval":    {"projects", "show", "lab/eval", "-json"},
		"/admin/v1/my/projects/lab%2Feval": {"my", "projects", "show", "lab/eval", "-json"},
	} {
		uri := ""
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			uri = r.RequestURI
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Setenv("GODWIT_URL", server.URL)
		var stdout, stderr bytes.Buffer
		cli(t.Context(), args, &stdout, &stderr)
		if server.Close(); uri != want {
			t.Fatalf("%v: %s, want %s", args, uri, want)
		}
	}
}

func TestAccountsShowRequestTarget(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for id, wantURI := range map[string]string{
		"a":         "/admin/v1/accounts/a",
		"a/b":       "/admin/v1/accounts/a%2Fb",
		"a b?c#d%e": "/admin/v1/accounts/a%20b%3Fc%23d%25e",
	} {
		var uri, method string
		var body []byte
		var header http.Header
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			uri, method, header = r.RequestURI, r.Method, r.Header.Clone()
			body, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"account_not_found","message":"no such account"}}`)
		}))
		t.Setenv("GODWIT_URL", server.URL)
		var stdout, stderr bytes.Buffer
		cli(t.Context(), []string{"accounts", "show", id, "-json"}, &stdout, &stderr)
		server.Close()
		if method != http.MethodGet || uri != wantURI || len(body) != 0 || header.Get("Content-Type") != "" {
			t.Fatalf("%q: %s %s body %q", id, method, uri, body)
		}
	}
}

func TestAccountsShowUsageErrors(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request sent for a usage error")
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	for _, args := range [][]string{{"accounts", "show"}, {"accounts", "show", ""}, {"accounts", "show", "a", "b"}} {
		var stderr bytes.Buffer
		if code := cli(t.Context(), args, io.Discard, &stderr); code != 2 {
			t.Fatalf("%q: exit %d", args, code)
		}
	}
}

func TestAccountsShowAnswerValidation(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, c := range replayCases(t) {
		if c.ID != "account-success" && c.ID != "account-none" {
			continue
		}
		valid := bytes.Clone(c.Expect.Body)
		for name, mutate := range map[string]func([]byte) []byte{
			"state": func(b []byte) []byte {
				return bytes.Replace(b, []byte(`"state":"normal"`), []byte(`"state":"idle"`), 1)
			},
			"file": func(b []byte) []byte {
				return bytes.Replace(b, []byte(`"file_status":"current"`), []byte(`"file_status":"gone"`), 1)
			},
			"extra":  func(b []byte) []byte { return bytes.Replace(b, []byte(`{"id"`), []byte(`{"extra":1,"id"`), 1) },
			"weight": func(b []byte) []byte { return bytes.Replace(b, []byte(`"weight":`), []byte(`"weight":"1","x":`), 1) },
			"callable": func(b []byte) []byte {
				return bytes.Replace(b, []byte(`"callable":true`), []byte(`"callable":"yes"`), 1)
			},
			"preset": func(b []byte) []byte { return bytes.Replace(b, []byte(`"preset":null`), []byte(`"preset":1`), 1) },
			"recovers": func(b []byte) []byte {
				return bytes.Replace(b, []byte(`"recovers_at":null`), []byte(`"recovers_at":"x"`), 1)
			},
			"proxy_set": func(b []byte) []byte {
				return bytes.Replace(b, []byte(`"proxy_set":false`), []byte(`"proxy_set":0`), 1)
			},
		} {
			mutated := mutate(bytes.Clone(valid))
			if bytes.Equal(mutated, valid) {
				continue
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(mutated)
			}))
			t.Setenv("GODWIT_URL", server.URL)
			var stdout, stderr bytes.Buffer
			code := cli(t.Context(), []string{"accounts", "show", "a", "-json"}, &stdout, &stderr)
			server.Close()
			if code != 1 || stdout.Len() != 0 {
				t.Errorf("%s/%s: exit %d", c.ID, name, code)
			}
		}
	}
}

func TestAdminSignedInteger(t *testing.T) {
	for _, raw := range []string{"0", "-3", "7"} {
		if !adminSignedInteger([]byte(raw)) {
			t.Fatalf("%s rejected", raw)
		}
	}
	for _, raw := range []string{"null", `"1"`, "1.5", "1e2", "true", "", "9223372036854775808"} {
		if adminSignedInteger([]byte(raw)) {
			t.Fatalf("%s accepted", raw)
		}
	}
}
