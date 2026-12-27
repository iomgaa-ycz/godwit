package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseAccountBytesRejectsUnlistableAutoModels(t *testing.T) {
	raw := []byte(`{"adapter":"up","auto_models":true,"credential":"test-only-credential"}`)
	if _, err := ParseAccountBytes("a", raw, func(string) bool { return false }); err == nil {
		t.Fatal("an account whose adapter cannot list models was accepted")
	} else {
		var classified *AccountValidationError
		if !errors.As(err, &classified) || classified.Message != "auto_models: unsupported by adapter" {
			t.Fatalf("unlistable adapter was not refused with its rule: %v", err)
		}
	}
	if _, err := ParseAccountBytes("a", raw, func(string) bool { return true }); err != nil {
		t.Fatalf("a listable adapter was refused: %v", err)
	}
}

func TestParseAccountBytesSharesDiskRules(t *testing.T) {
	for _, raw := range []string{
		`{"adapter":"up","models":["m",{"name":"n","alias":"a"}],"credential":"test-only-credential","settings":{"nested":true}}`,
		`{"adapter":"up","models":["m"],"models":["n"]}`,
		`{"adapter":"up","models":[{"name":"n","alias":"a","extra":true}]}`,
		`{"adapter":"up","models":["m"],"credential":" test-only-credential"}`,
		`{"adapter":"up","models":["m"],"template":true,"max_rpm":0}`,
		`{"adapter":"up","models":["m"],"weight":1001}`,
		`{"adapter":"up","models":["m"],"unknown":"test-only-private"}`,
		`{"adapter":"up","models":["m"]} {}`,
	} {
		path := filepath.Join(t.TempDir(), "a.json")
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		disk, _, diskErr := ReadAccount(path)
		parsed, err := ParseAccountBytes("a", []byte(raw))
		if (diskErr == nil) != (err == nil) {
			t.Fatalf("disk and bytes differ: %v %v", diskErr, err)
		}
		if err == nil && !reflect.DeepEqual(disk, parsed) {
			t.Fatal("different account data")
		}
		if err != nil {
			var classified *AccountValidationError
			if !errors.As(err, &classified) || classified.Message != "definition: invalid" {
				t.Fatal("unclassified failure")
			}
		}
	}
	for _, raw := range []string{`{}`, `{"adapter":"up","models":[]}`, `{"adapter":"up","models":["m"],"proxy":"ftp://invalid.example"}`} {
		if _, err := ParseAccountBytes("a", []byte(raw)); err == nil {
			t.Fatal("table invariant was not checked")
		}
	}
}

func TestParseAccountBytesRejectsInvalidUTF8(t *testing.T) {
	for name, raw := range map[string]string{
		"in a string":       "{\"adapter\":\"up\",\"models\":[\"m\"],\"settings\":{\"k\":\"\xff\"}}",
		"in a key":          "{\"adapter\":\"up\",\"models\":[\"m\"],\"settings\":{\"\xc3\":1}}",
		"in a scalar field": "{\"adapter\":\"up\",\"models\":[\"m\"],\"weight\":\"\xff\"}",
		"truncated":         "{\"adapter\":\"up\",\"models\":[\"m\"],\"settings\":{\"k\":\"\xe4\xbd\"}}",
	} {
		_, err := ParseAccountBytes("a", []byte(raw))
		var classified *AccountValidationError
		if !errors.As(err, &classified) || classified.Message != "definition: invalid" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := ParseAccountBytes("a", []byte("{\"adapter\":\"up\",\"models\":[\"m\"],\"settings\":{\"k\":\"你好\"}}")); err != nil {
		t.Fatalf("valid UTF-8 refused: %v", err)
	}
}
