package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestDiscoveryAccountFieldsUseTheSameFileAndWriteValidation(t *testing.T) {
	for _, c := range []struct{ raw, message string }{
		{`{"adapter":"up","auto_models":true}`, ""},
		{`{"adapter":"up","models":[],"auto_models":true,"exclude_models":["re:m.*"]}`, ""},
		{`{"adapter":"up","models":["m"],"auto_models":null,"exclude_models":null}`, ""},
		{`{"adapter":"up","models":["m"],"exclude_models":[]}`, ""},
		{`{"adapter":"up","models":[]}`, "models: required"},
		{`{"adapter":"up","models":["m"],"exclude_models":["x"]}`, "exclude_models: requires auto_models"},
		{`{"adapter":"up","models":["m"],"template":true,"auto_models":false}`, "auto_models: forbidden for template"},
		{`{"adapter":"up","models":["m"],"template":true,"exclude_models":[]}`, "exclude_models: forbidden for template"},
		{`{"adapter":"up","auto_models":true,"exclude_models":["re:("]}`, "exclude_models: invalid"},
	} {
		t.Run(c.raw, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a.json")
			if err := os.WriteFile(p, []byte(c.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			disk, _, diskErr := ReadAccount(p)
			if diskErr == nil {
				_, diskErr = account.New([]account.Account{disk})
			}
			_, writeErr := ParseAccountBytes("a", []byte(c.raw))
			if c.message == "" {
				if diskErr != nil || writeErr != nil {
					t.Fatal(diskErr, writeErr)
				}
			} else {
				var validation *AccountValidationError
				if diskErr == nil || !errors.As(writeErr, &validation) || validation.Message != c.message {
					t.Fatalf("disk=%v write=%v, want %s", diskErr, writeErr, c.message)
				}
			}
		})
	}
}
