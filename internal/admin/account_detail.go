package admin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type AccountReader interface {
	AdminAccount(string, time.Time) (engine.AdminAccount, error)
}

type accountDetail struct {
	accountStatus
	SnapshotAt string          `json:"snapshot_at"`
	File       json.RawMessage `json:"file"`
	FileStatus string          `json:"file_status"`
}

var errAccountFile = errors.New("account file is not an object")

var secretKeys = []string{"credential", "proxy"}

func stripSecretKeys(raw []byte) (json.RawMessage, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowInvalidUTF8(true))
	var out bytes.Buffer
	enc := jsontext.NewEncoder(&out, jsontext.AllowInvalidUTF8(true))
	begin, err := dec.ReadToken()
	if err != nil || begin.Kind() != '{' {
		return nil, errAccountFile
	}
	if err := enc.WriteToken(begin); err != nil {
		return nil, fmt.Errorf("write account file: %w", err)
	}
	for dec.PeekKind() != '}' {
		nameToken, err := dec.ReadToken()
		if err != nil {
			return nil, fmt.Errorf("read account file key: %w", err)
		}
		name := nameToken.String()
		value, err := dec.ReadValue()
		if err != nil {
			return nil, fmt.Errorf("read account file value: %w", err)
		}
		if secretKey(name) {
			continue
		}
		if err := enc.WriteToken(jsontext.String(name)); err != nil {
			return nil, fmt.Errorf("write account file key: %w", err)
		}
		if err := enc.WriteValue(value); err != nil {
			return nil, fmt.Errorf("write account file value: %w", err)
		}
	}
	end, err := dec.ReadToken()
	if err != nil {
		return nil, fmt.Errorf("read account file end: %w", err)
	}
	if err := enc.WriteToken(end); err != nil {
		return nil, fmt.Errorf("write account file end: %w", err)
	}
	return json.RawMessage(bytes.TrimSpace(out.Bytes())), nil
}

func secretKey(name string) bool {
	for _, secret := range secretKeys {
		if strings.EqualFold(name, secret) {
			return true
		}
	}
	return false
}

func (h *Handler) validAccountFile(id string, raw []byte) bool {
	if h.writes.Validator == nil {
		return false
	}
	a, err := config.ParseAccountBytes(id, raw, h.writes.Validator.ListsModels)
	return err == nil && h.writes.Validator.ValidateAccountSettings(a.Adapter, a.Settings) == nil
}

func (h *Handler) accountFile(id string) (json.RawMessage, string) {
	if h.writes.DataDir == "" {
		return nil, "unreadable"
	}
	raw, err := h.readFile(config.AccountPath(h.writes.DataDir, id))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, "missing"
	case err != nil:
		return nil, "unreadable"
	}
	if !h.validAccountFile(id, raw) {
		return nil, "invalid"
	}
	file, err := stripSecretKeys(raw)
	if err != nil {
		return nil, "invalid"
	}
	sum := sha256.Sum256(raw)
	if h.writes.Hashes != nil {
		if registered, ok := h.writes.Hashes.AccountHash(id); ok && registered == hex.EncodeToString(sum[:]) {
			return file, "current"
		}
	}
	return file, "changed"
}

func (h *Handler) readAccount(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	id := args.Path("id")
	reader, ok := h.backend.(AccountReader)
	if !ok || !config.ValidAccountID(id) {
		writeError(w, 404, "account_not_found")
		return
	}
	now := h.now()
	view, err := reader.AdminAccount(id, now)
	switch {
	case errors.Is(err, account.ErrUnknownAccount):
		writeError(w, 404, "account_not_found")
		return
	case errors.Is(err, account.ErrTemplateAccount):
		writeError(w, 400, "template_account")
		return
	case err != nil:
		h.log.Error("account detail read failed", "account", id, "err", err)
		writeError(w, 500, "internal_error")
		return
	}
	file, status := h.accountFile(id)
	writeJSON(w, 200, accountDetail{accountStatus: accountView(view, h.sourceTags()[id], presets(), now), SnapshotAt: snapshotTime(now), File: file, FileStatus: status})
}

func readAccountFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read account file: %w", err)
	}
	return raw, nil
}
