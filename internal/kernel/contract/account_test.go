package contract_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const rawValue = "not-a-real-credential-value"

type withExported struct {
	Name string
	Cred contract.Credential
}

type withUnexported struct {
	name string
	cred contract.Credential
}

func assertNoSecret(t *testing.T, what, out string) {
	t.Helper()
	hexSecret := fmt.Sprintf("%x", rawValue)
	if strings.Contains(out, rawValue) || strings.Contains(out, hexSecret) {
		t.Errorf("%s leaks the credential: %s", what, out)
	}
}

func TestCredentialDoesNotPrint(t *testing.T) {
	t.Parallel()
	c := contract.NewCredential([]byte(rawValue))
	values := map[string]any{
		"credential":        c,
		"pointer":           &c,
		"exported field":    withExported{Name: "a", Cred: c},
		"unexported field":  withUnexported{name: "a", cred: c},
		"pointer to struct": &withUnexported{name: "a", cred: c},
	}
	for what, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			assertNoSecret(t, what+" "+verb, fmt.Sprintf(verb, v))
		}
		for _, h := range []struct {
			name string
			make func(*bytes.Buffer) slog.Handler
		}{
			{"json", func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) }},
			{"text", func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) }},
		} {
			var buf bytes.Buffer
			slog.New(h.make(&buf)).Info("msg", "v", v)
			assertNoSecret(t, what+" slog "+h.name, buf.String())
			if buf.Len() == 0 {
				t.Errorf("%s slog %s wrote nothing", what, h.name)
			}
		}
	}
}

func TestCredentialRefusesJSON(t *testing.T) {
	t.Parallel()
	c := contract.NewCredential([]byte(rawValue))
	if out, err := json.Marshal(c); err == nil {
		t.Errorf("json.Marshal(credential) = %s, want an error", out)
	}
	if out, err := json.Marshal(withExported{Cred: c}); err == nil {
		t.Errorf("json.Marshal(struct with credential) = %s, want an error", out)
	}
}

func TestCredentialReveal(t *testing.T) {
	t.Parallel()
	src := []byte(rawValue)
	c := contract.NewCredential(src)
	src[0] = 'X'
	got := c.Reveal()
	if string(got) != rawValue {
		t.Errorf("Reveal() = %q, want %q", got, rawValue)
	}
	got[0] = 'Y'
	if string(c.Reveal()) != rawValue {
		t.Error("changing Reveal's result changed the credential")
	}
	var zero contract.Credential
	if !zero.IsZero() || zero.Reveal() != nil {
		t.Error("the zero credential is not empty")
	}
}
