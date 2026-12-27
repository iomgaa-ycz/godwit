package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const detailBase = `{"adapter":"up","models":["m"],"credential":"` + secretCredential + `","proxy":"http://proxy-user:` + secretProxy + `@proxy.invalid:8080","settings":{"base_url":"https://upstream.invalid/v1"},"weight":2}`

var errAdapterRejected = errors.New("fixture adapter rejection")

type detailFiles struct {
	hashes map[string]string
}

func (*detailFiles) ListsModels(string) bool { return false }

func (*detailFiles) ValidateAccountSettings(adapter string, _ json.RawMessage) error {
	if adapter == "rejected" {
		return errAdapterRejected
	}
	return nil
}

func (d *detailFiles) AccountHash(id string) (string, bool) {
	hash, ok := d.hashes[id]
	return hash, ok
}

func fileHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func detailFixture(t *testing.T, name string) (*Handler, string, *detailFiles) {
	t.Helper()
	h, key, b := adminFixture(t, false)
	b.quota = nil
	dir := t.TempDir()
	accounts := filepath.Join(dir, "accounts")
	if err := os.Mkdir(accounts, 0o700); err != nil {
		t.Fatal(err)
	}
	files := &detailFiles{hashes: map[string]string{}}
	put := func(id, content string, registered string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(accounts, id+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if registered != "" {
			files.hashes[id] = registered
		}
	}
	content := detailBase
	switch strings.TrimPrefix(name, "detail_") {
	case "changed":
		put("a", content, "0000")
	case "missing":
	case "unreadable":
		if err := os.Mkdir(filepath.Join(accounts, "a.json"), 0o700); err != nil {
			t.Fatal(err)
		}
	case "invalid":
		content = `{"adapter":"up","models":["m"],"unknown_field":1}`
		put("a", content, fileHash(content))
	case "rejected":
		content = `{"adapter":"rejected","models":["m"]}`
		put("a", content, fileHash(content))
	case "settings_empty":
		content = `{"adapter":"up","models":["m"],"settings":{}}`
		put("a", content, fileHash(content))
	case "settings_null":
		content = `{"adapter":"up","models":["m"],"settings":null}`
		put("a", content, fileHash(content))
	case "settings_absent":
		content = `{"adapter":"up","models":["m"]}`
		put("a", content, fileHash(content))
	case "none":
		put("none", content, fileHash(content))
	default:
		put("a", content, fileHash(content))
	}
	h.writes = WriteConfig{DataDir: dir, Validator: files, Hashes: files}
	return h, key, files
}
