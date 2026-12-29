package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/redact"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

type (
	SettingsValidator interface {
		ValidateAccountSettings(string, json.RawMessage) error
		ListsModels(string) bool
	}

	AccountHashes interface{ AccountHash(string) (string, bool) }

	ModelRefresher interface {
		Refresh(context.Context, string) (engine.RefreshOutcome, error)
	}

	WriteConfig struct {
		DataDir      string
		Validator    SettingsValidator
		Hashes       AccountHashes
		Discovery    ModelRefresher
		DiscoveryDir bool
	}
)

type writeRequest struct {
	Account    string          `json:"account"`
	Preset     string          `json:"preset"`
	Definition json.RawMessage `json:"definition"`
	Patch      json.RawMessage `json:"patch"`
}

func uniqueJSON(raw []byte) bool {
	dec := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowInvalidUTF8(true))
	for {
		if _, err := dec.ReadToken(); err != nil {
			return errors.Is(err, io.EOF)
		}
	}
}

func (h *Handler) writeAccount(w http.ResponseWriter, r *http.Request, raw []byte) (string, string) {
	return h.writeAccountGuarded(w, r, raw, nil)
}

func (h *Handler) writeAccountGuarded(w http.ResponseWriter, r *http.Request, raw []byte, baseline *[sha256.Size]byte) (id, result string) {
	result = "bad_request"
	fail := func(status int, code string) (string, string) { writeError(w, status, code); return id, code }
	var body writeRequest
	if !uniqueJSON(raw) || json.Unmarshal(raw, &body) != nil || !config.ValidAccountID(body.Account) {
		return fail(400, "bad_request")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return fail(400, "bad_request")
	}
	presetRaw, hasPreset := fields["preset"]
	if hasPreset && (bytes.Equal(bytes.TrimSpace(presetRaw), []byte("null")) || json.Unmarshal(presetRaw, &body.Preset) != nil) {
		return fail(400, "bad_request")
	}
	id = body.Account
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.writes.DataDir == "" || h.writes.Validator == nil || h.writes.Hashes == nil {
		return fail(500, "internal_error")
	}
	path := config.AccountPath(h.writes.DataDir, id)
	before, err := os.ReadFile(path) //nolint:gosec
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.log.Error("account file read failed", "account", redact.ManagementSecrets(id), "err", err)
		return fail(500, "account_write_failed")
	}
	create := r.URL.Path == "/admin/v1/accounts/create"
	remove := r.URL.Path == "/admin/v1/accounts/delete"
	if create && exists {
		return fail(409, "account_exists")
	}
	if !create && !exists {
		return fail(404, "account_not_found")
	}
	beforeHash, loaded := h.writes.Hashes.AccountHash(id)
	var after []byte
	if !remove {
		var object map[string]any
		if create {
			object, err = decodeObject(body.Definition)
			if err != nil || object == nil {
				return fail(400, "bad_request")
			}
			if hasPreset {
				found := false
				for _, p := range presets() {
					if p.ID != body.Preset {
						continue
					}
					found = true
					if adapter, ok := object["adapter"]; ok && adapter != p.Adapter {
						return fail(400, "bad_request")
					}
					object["adapter"] = p.Adapter
					if settings, ok := object["settings"]; ok {
						object["settings"] = mergePatch(p.Settings, settings)
					} else {
						object["settings"] = p.Settings
					}
					break
				}
				if !found {
					return fail(400, "unknown_preset")
				}
			}
			h.defaultAutoModels(object)
		} else {
			patch, parseErr := decodeObject(body.Patch)
			if parseErr != nil || patch == nil {
				return fail(400, "bad_request")
			}
			object, err = decodeObject(before)
			if err != nil || object == nil {
				return h.invalidAccount(w, id, "definition: invalid")
			}
			if !uniqueJSON(before) || ambiguousNames(object) || ambiguousNames(patch) {
				return h.invalidAccount(w, id, "definition: invalid")
			}
			if baseline != nil && !credentialMatches(object, *baseline) {
				return fail(409, "account_changed")
			}
			object = mergePatch(object, patch).(map[string]any)
		}
		if ambiguousNames(object) {
			return h.invalidAccount(w, id, "definition: invalid")
		}
		after, err = json.MarshalIndent(object, "", "  ")
		if err != nil {
			return fail(500, "internal_error")
		}
		after = append(after, '\n')
		if result := h.validateAccount(w, id, after, true); result != "" {
			return id, result
		}
	}
	if !sameFile(path, before, exists) {
		return fail(409, "account_changed")
	}
	published := false
	if remove {
		err = os.Remove(path)
	} else if create {
		published, err = filekit.CreateFile(path, after, 0o600)
	} else {
		err = filekit.WriteFile(path, after, 0o600)
	}
	if err != nil {

		h.log.Error("account file write failed", "account", redact.ManagementSecrets(id), "published", published, "err", err)
		if !published {
			if create && errors.Is(err, os.ErrExist) {
				return fail(409, "account_exists")
			}
			return fail(500, "account_write_failed")
		}
	}
	reply, err := h.accountReload(r.Context())
	if err != nil {
		return failReload(w, id, err)
	}
	if h.writeApplied(id, after, remove, loaded, reply) {
		writeJSON(w, 200, map[string]any{"account": id, "result": "applied", "reload": reply})
		return id, "applied"
	}
	if !sameFile(path, after, !remove) {
		h.log.Warn("account rollback skipped: file changed", "account", redact.ManagementSecrets(id))
		return fail(409, "account_refused")
	}
	if exists {
		err = filekit.WriteFile(path, before, 0o600)
	} else {
		err = os.Remove(path)
	}
	if err == nil {
		var recovery watcher.ReloadResult
		recovery, err = h.accountReload(context.WithoutCancel(r.Context()))
		if err == nil {
			err = h.rollbackApplied(id, before, exists, beforeHash, loaded, recovery)
		}
	}
	if err != nil {
		h.log.Error("account rollback failed", "account", redact.ManagementSecrets(id), "err", err)
		return fail(500, "internal_error")
	}
	return fail(409, "account_refused")
}

func credentialMatches(object map[string]any, baseline [sha256.Size]byte) bool {
	if adapter, _ := definitionField(object, "adapter"); adapter != "codex" {
		return false
	}
	if template, _ := definitionField(object, "template"); template == true {
		return false
	}
	value, _ := definitionField(object, "credential")
	text := ""
	switch value := value.(type) {
	case nil:
	case string:
		text = value
	default:
		return false
	}
	current := []byte(text)
	defer clear(current)
	return sha256.Sum256(current) == baseline
}

func exactCredentialName(object map[string]any) bool {
	_, exact := object["credential"]
	_, loose := definitionField(object, "credential")
	return exact || !loose
}

func sameFile(path string, want []byte, exists bool) bool {
	current, err := os.ReadFile(path) //nolint:gosec
	if !exists {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && bytes.Equal(current, want)
}

func (h *Handler) invalidAccount(w http.ResponseWriter, id, message string) (string, string) {
	h.log.Warn("account definition rejected", "account", redact.ManagementSecrets(id), "rule", message)
	writeJSON(w, 400, map[string]any{"error": map[string]string{"code": "invalid_account", "message": message}})
	return id, "invalid_account"
}

func (h *Handler) accountReload(ctx context.Context) (watcher.ReloadResult, error) {
	return h.catchUp(ctx, false)
}

func (h *Handler) requestedReload(ctx context.Context) (watcher.ReloadResult, error) {
	return h.catchUp(ctx, true)
}

func (h *Handler) catchUp(ctx context.Context, requested bool) (watcher.ReloadResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reload := h.watcher.Reload
	if tracked, ok := h.watcher.(RequestedReloader); ok && requested {
		reload = tracked.ReloadRequested
	}
	reply, err := reload(ctx)
	if err != nil {
		return watcher.ReloadResult{}, fmt.Errorf("account catch-up: %w", err)
	}
	return reply, nil
}

func failReload(w http.ResponseWriter, id string, err error) (string, string) {
	code, status := "reload_unavailable", 503
	if errors.Is(err, context.DeadlineExceeded) {
		code, status = "reload_timeout", 504
	}
	writeError(w, status, code)
	return id, code
}

func (h *Handler) writeApplied(id string, after []byte, remove, loaded bool, reply watcher.ReloadResult) bool {
	for _, source := range reply.Results {
		if source.Source == id+".json" && source.Result != "applied" {
			return false
		}
	}
	return h.accountStateMatches(id, after, remove, loaded)
}

func (h *Handler) rollbackApplied(id string, before []byte, exists bool, beforeHash string, loaded bool, reply watcher.ReloadResult) error {
	if !sameFile(config.AccountPath(h.writes.DataDir, id), before, exists) {
		return errors.New("restored account file changed")
	}
	hash, known := h.writes.Hashes.AccountHash(id)
	restored := known && hash == beforeHash
	if !loaded {
		restored = !known
		for _, account := range h.backend.AdminAccounts(h.now()) {
			if account.ID == id {
				restored = false
				break
			}
		}
	}
	if exists && known {
		sum := sha256.Sum256(before)
		restored = restored || hash == hex.EncodeToString(sum[:])
	}
	if restored {
		return nil
	}
	for _, source := range reply.Results {
		if (source.Source == id+".json" || source.Source == "accounts") && source.Result != "applied" {
			return errors.New("rollback catch-up reported a target failure")
		}
	}
	return errors.New("rollback target identity was not restored")
}

func (h *Handler) accountStateMatches(id string, after []byte, remove, loaded bool) bool {
	if remove {
		if !sameFile(config.AccountPath(h.writes.DataDir, id), nil, false) {
			return false
		}
		accounts := h.backend.AdminAccounts(h.now())
		_, known := h.writes.Hashes.AccountHash(id)

		if !loaded && !known && len(accounts) == 0 {
			return true
		}
		for _, a := range accounts {
			if a.ID == id {
				return false
			}
		}

		return !known
	}
	sum := sha256.Sum256(after)
	hash, known := h.writes.Hashes.AccountHash(id)
	return known && hash == hex.EncodeToString(sum[:])
}

func definitionField(object map[string]any, name string) (any, bool) {
	for key, value := range object {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return nil, false
}

func (h *Handler) defaultAutoModels(object map[string]any) {
	if models, ok := definitionField(object, "models"); ok {
		switch list := models.(type) {
		case nil:
		case []any:
			if len(list) != 0 {
				return
			}
		default:
			return
		}
	}
	if _, ok := definitionField(object, "auto_models"); ok {
		return
	}
	if template, _ := definitionField(object, "template"); template == true {
		return
	}
	adapter, _ := definitionField(object, "adapter")
	name, _ := adapter.(string)
	if name == "" || !h.writes.Validator.ListsModels(name) {
		return
	}
	object["auto_models"] = true
}

func (h *Handler) validateAccount(w http.ResponseWriter, id string, after []byte, checkSeed bool) string {
	a, parseErr := config.ParseAccountBytes(id, after, h.writes.Validator.ListsModels)
	if parseErr != nil {
		var invalid *config.AccountValidationError
		message := "definition: invalid"
		if errors.As(parseErr, &invalid) {
			message = invalid.Message
		}
		_, result := h.invalidAccount(w, id, message)
		return result
	}
	if err := h.writes.Validator.ValidateAccountSettings(a.Adapter, a.Settings); err != nil {
		if errors.Is(err, engine.ErrAdapterUnavailable) {
			writeError(w, 400, "adapter_unavailable")
			return "adapter_unavailable"
		}
		_, result := h.invalidAccount(w, id, "settings: rejected by adapter")
		return result
	}
	if checkSeed && a.Adapter == "codex" && !a.Template {
		seed := a.Credential.Reveal()
		_, seedErr := codexauth.ParseSeed(seed)
		clear(seed)
		if seedErr != nil {
			_, result := h.invalidAccount(w, id, "credential: invalid seed")
			return result
		}
	}
	return ""
}
