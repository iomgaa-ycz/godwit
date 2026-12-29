package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type LoginClient interface {
	Start(context.Context, string) (codexauth.Device, error)
	Complete(context.Context, string, codexauth.Device) (codexauth.Record, string, error)
}

type LoginConfig struct {
	Factory     func(globalProxy func() string) LoginClient
	GlobalProxy func() string
}

type loginStatus struct {
	Session  string  `json:"session"`
	Status   string  `json:"status"`
	Account  string  `json:"account"`
	PlanType *string `json:"plan_type,omitempty"`
	Error    string  `json:"error,omitempty"`
}

type reloginState struct {
	baseline [sha256.Size]byte
	identity codexauth.LoginIdentity
}

type loginSession struct {
	reply          loginStatus
	expires, ended time.Time
	cancel         context.CancelFunc
	relogin        *reloginState
}

type loginManager struct {
	mu       sync.Mutex
	config   LoginConfig
	sessions map[string]*loginSession
	active   map[string]*loginSession
	stopped  bool
}

func (h *Handler) ConfigureLogins(config LoginConfig) {
	h.logins.config = config
}

func (h *Handler) StopLogins() {
	h.logins.mu.Lock()
	defer h.logins.mu.Unlock()
	h.logins.stopped = true
	for _, session := range h.logins.active {
		if session.reply.Status == "pending" {
			h.finishLogin(session, "cancelled", "")
		}
	}
}

func (h *Handler) finishLogin(session *loginSession, status, code string) {
	session.reply.Status, session.reply.Error = status, code
	session.ended = h.now()
	session.cancel()
	delete(h.logins.active, session.reply.Account)
	if session.reply.Session != "" {
		h.log.Info("management login ended", "operation", "codex_login", "account", redact.ManagementSecrets(session.reply.Account), "status", status, "reason", code)
	}
}

func (h *Handler) cleanupLogins(now time.Time) {
	h.logins.mu.Lock()
	defer h.logins.mu.Unlock()
	h.cleanupLoginsLocked(now)
}

func (h *Handler) cleanupLoginsLocked(now time.Time) {
	for id, session := range h.logins.sessions {
		if session.reply.Status == "pending" && !now.Before(session.expires) {
			h.finishLogin(session, "expired", "")
		}
		if !session.ended.IsZero() && !now.Before(session.ended.Add(time.Minute)) {
			delete(h.logins.sessions, id)
		}
	}
}

func (h *Handler) loginOperation(w http.ResponseWriter, r *http.Request, raw []byte, who principal) (string, string) {
	if strings.HasSuffix(r.URL.Path, "/start") {
		return h.startLogin(w, r, raw, who)
	}
	if strings.HasSuffix(r.URL.Path, "/relogin") {
		return h.startRelogin(w, r, raw, who)
	}
	var fields map[string]json.RawMessage
	var id string
	if !uniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["session"], &id) != nil || id == "" {
		writeError(w, 400, "bad_request")
		return "", "bad_request"
	}
	h.logins.mu.Lock()
	h.cleanupLoginsLocked(h.now())
	session := h.logins.sessions[id]
	if session == nil {
		h.logins.mu.Unlock()
		writeError(w, 404, "login_session_not_found")
		return "", "login_session_not_found"
	}
	if strings.HasSuffix(r.URL.Path, "/cancel") {
		if session.reply.Status == "pending" {
			h.finishLogin(session, "cancelled", "")
		}
		h.log.Info("management login cancel", append([]any{"operation", "codex_login_cancel", "account", redact.ManagementSecrets(session.reply.Account), "status", session.reply.Status}, who.attrs()...)...)
	}
	reply := session.reply
	h.logins.mu.Unlock()
	writeJSON(w, 200, reply)
	return reply.Account, reply.Status
}

func loginHasModels(raw json.RawMessage) bool {
	var models []json.RawMessage
	return json.Unmarshal(raw, &models) == nil && len(models) != 0
}

func (h *Handler) startLogin(w http.ResponseWriter, r *http.Request, raw []byte, who principal) (id, result string) {
	began := h.now()
	defer func() {
		h.log.Info("management login start", append([]any{"operation", "codex_login_start", "account", redact.ManagementSecrets(id), "status", result}, who.attrs()...)...)
	}()
	fail := func(status int, code string) (string, string) { writeError(w, status, code); return id, code }
	var fields map[string]json.RawMessage
	if !uniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["account"], &id) != nil || !config.ValidAccountID(id) {
		id = ""
		return fail(400, "bad_request")
	}
	for name := range fields {
		if name != "account" && name != "models" && name != "auto_models" && name != "exclude_models" && name != "proxy" && name != "settings" {
			return fail(400, "bad_request")
		}
	}
	if h.writes.DataDir == "" || h.writes.Validator == nil || h.writes.Hashes == nil || h.logins.config.Factory == nil {
		return fail(500, "internal_error")
	}
	if _, err := os.Lstat(config.AccountPath(h.writes.DataDir, id)); err == nil {
		return fail(409, "account_exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		h.log.Error("login preflight failed", "reason", "account_write_failed")
		return fail(500, "account_write_failed")
	}
	definition := map[string]json.RawMessage{"adapter": json.RawMessage(`"codex"`), "credential": json.RawMessage(`"pending"`)}
	if raw, ok := fields["models"]; ok {
		definition["models"] = raw
	}
	for _, name := range []string{"auto_models", "exclude_models"} {
		if raw, ok := fields[name]; ok {
			definition[name] = raw
		}
	}
	if _, ok := fields["auto_models"]; !ok && !loginHasModels(fields["models"]) {
		definition["auto_models"] = json.RawMessage(`true`)
	}
	if raw, ok := fields["settings"]; ok {
		if object, err := decodeObject(raw); err != nil || object == nil {
			_, result := h.invalidAccount(w, id, "settings: invalid")
			return id, result
		}
		definition["settings"] = raw
	}
	proxy := ""
	if raw, ok := fields["proxy"]; ok {
		if string(raw) == "null" || json.Unmarshal(raw, &proxy) != nil {
			_, result := h.invalidAccount(w, id, "proxy: invalid")
			return id, result
		}
		definition["proxy"] = raw
	}

	preflight, err := json.Marshal(definition)
	if err != nil {
		_, result := h.invalidAccount(w, id, "definition: invalid")
		return id, result
	}
	if result := h.validateAccount(w, id, preflight, false); result != "" {
		return id, result
	}
	if proxy == "" && h.logins.config.GlobalProxy == nil {
		return fail(500, "internal_error")
	}
	return h.launchLogin(w, r, began, id, proxy, definition, nil)
}

func (h *Handler) startRelogin(w http.ResponseWriter, r *http.Request, raw []byte, who principal) (id, result string) {
	began := h.now()
	defer func() {
		h.log.Info("management login start", append([]any{"operation", "codex_login_relogin", "account", redact.ManagementSecrets(id), "status", result}, who.attrs()...)...)
	}()
	fail := func(status int, code string) (string, string) { writeError(w, status, code); return id, code }
	var fields map[string]json.RawMessage
	if !uniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["account"], &id) != nil || !config.ValidAccountID(id) {
		id = ""
		return fail(400, "bad_request")
	}
	if h.writes.DataDir == "" || h.writes.Validator == nil || h.writes.Hashes == nil || h.logins.config.Factory == nil {
		return fail(500, "internal_error")
	}
	file, err := h.readFile(config.AccountPath(h.writes.DataDir, id))
	if errors.Is(err, os.ErrNotExist) {
		return fail(404, "account_not_found")
	} else if err != nil {
		h.log.Error("login preflight failed", "reason", "account_write_failed")
		return fail(500, "account_write_failed")
	}
	defer clear(file)
	if result := h.validateAccount(w, id, file, false); result != "" {
		return id, result
	}
	current, err := config.ParseAccountBytes(id, file, h.writes.Validator.ListsModels)
	if err != nil {
		_, result := h.invalidAccount(w, id, "definition: invalid")
		return id, result
	}
	switch {
	case current.Template:
		return fail(400, "template_account")
	case current.Adapter != "codex":
		_, result := h.invalidAccount(w, id, "adapter: not codex")
		return id, result
	case current.Proxy == "" && h.logins.config.GlobalProxy == nil:
		return fail(500, "internal_error")
	}
	seed := current.Credential.Reveal()
	defer clear(seed)
	if object, parseErr := decodeObject(file); parseErr != nil || !uniqueJSON(file) || ambiguousNames(object) || !exactCredentialName(object) {
		_, result := h.invalidAccount(w, id, "definition: invalid")
		return id, result
	}
	state := &reloginState{baseline: sha256.Sum256(seed), identity: codexauth.SeedLoginIdentity(seed)}
	return h.launchLogin(w, r, began, id, current.Proxy, map[string]json.RawMessage{}, state)
}

func (h *Handler) launchLogin(w http.ResponseWriter, r *http.Request, began time.Time, id, proxy string, definition map[string]json.RawMessage, relogin *reloginState) (string, string) {
	fail := func(status int, code string) (string, string) { writeError(w, status, code); return id, code }
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), max(0, began.Add(15*time.Minute).Sub(h.now())))
	session := &loginSession{reply: loginStatus{Account: id, Status: "pending"}, expires: began.Add(15 * time.Minute), cancel: cancel, relogin: relogin}
	h.logins.mu.Lock()
	h.cleanupLoginsLocked(h.now())
	switch {
	case h.logins.stopped:
		h.logins.mu.Unlock()
		cancel()
		return fail(503, "reload_unavailable")
	case h.logins.active[id] != nil:
		h.logins.mu.Unlock()
		cancel()
		return fail(409, "login_in_progress")
	case len(h.logins.active) >= 8:
		h.logins.mu.Unlock()
		cancel()
		return fail(429, "login_sessions_full")
	}
	h.logins.active[id] = session
	h.logins.mu.Unlock()
	established := false
	defer func() {
		if !established {
			cancel()
			h.logins.mu.Lock()
			if h.logins.active[id] == session {
				delete(h.logins.active, id)
			}
			h.logins.mu.Unlock()
		}
	}()

	stopDisconnect := context.AfterFunc(r.Context(), cancel)
	defer stopDisconnect()
	client := h.logins.config.Factory(h.logins.config.GlobalProxy)
	device, err := client.Start(ctx, proxy)
	stopDisconnect()
	if err != nil {
		h.log.Warn("login start failed", "reason", "login_upstream_failed")
		return fail(502, "login_upstream_failed")
	}
	h.logins.mu.Lock()
	if h.logins.stopped || ctx.Err() != nil || !h.now().Before(session.expires) {
		h.logins.mu.Unlock()
		return fail(502, "login_upstream_failed")
	}
	session.reply.Session = rand.Text()
	for h.logins.sessions[session.reply.Session] != nil {
		session.reply.Session = rand.Text()
	}
	h.logins.sessions[session.reply.Session] = session
	established = true
	reply := map[string]any{"session": session.reply.Session, "verification_url": device.VerificationURL, "user_code": device.UserCode, "expires_at": session.expires.UTC().Format(time.RFC3339)}
	h.logins.mu.Unlock()
	go h.completeLogin(ctx, session, client, proxy, device, definition)
	writeJSON(w, 200, reply)
	return id, "pending"
}

func (h *Handler) completeLogin(ctx context.Context, session *loginSession, client LoginClient, proxy string, device codexauth.Device, definition map[string]json.RawMessage) {
	defer func() {
		if recover() != nil {
			h.log.Error("login worker panicked", "reason", "internal_error")
			h.logins.mu.Lock()
			switch session.reply.Status {
			case "pending":
				h.finishLogin(session, "failed", "upstream_failed")
			case "writing":
				h.finishLogin(session, "failed", "internal_error")
			}
			h.logins.mu.Unlock()
		}
	}()
	record, plan, err := client.Complete(ctx, proxy, device)
	h.logins.mu.Lock()
	if session.reply.Status != "pending" {
		h.logins.mu.Unlock()
		return
	}
	if !h.now().Before(session.expires) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		h.finishLogin(session, "expired", "")
		h.logins.mu.Unlock()
		return
	}
	if err != nil {
		code := "upstream_failed"
		switch {
		case errors.Is(err, codexauth.ErrDenied):
			code = "denied"
		case errors.Is(err, codexauth.ErrTokenExchange):
			code = "token_exchange_failed"
		case errors.Is(err, codexauth.ErrExpired):
			h.finishLogin(session, "expired", "")
			h.logins.mu.Unlock()
			return
		}
		h.finishLogin(session, "failed", code)
		h.logins.mu.Unlock()
		return
	}
	if state := session.relogin; state != nil {
		if !state.identity.Verifiable() {
			h.log.Info("management login identity unverified", "operation", "codex_login_relogin", "account", redact.ManagementSecrets(session.reply.Account), "reason", "原登录身份无法核对")
		}
		if !state.identity.Admits(record.LoginIdentity()) {
			h.finishLogin(session, "failed", "account_mismatch")
			h.logins.mu.Unlock()
			return
		}
	}
	session.reply.Status = "writing"
	h.logins.mu.Unlock()
	seed, err := record.AuthJSON()
	if err != nil {
		panic("login seed encoding failed")
	}
	credential, err := json.Marshal(string(seed))
	clear(seed)
	if err != nil {
		panic("login credential encoding failed")
	}
	path, body, baseline := "/admin/v1/accounts/create", "definition", (*[sha256.Size]byte)(nil)
	if session.relogin != nil {
		path, body, baseline = "/admin/v1/accounts/update", "patch", &session.relogin.baseline
	}
	definition["credential"] = credential
	raw, err := json.Marshal(map[string]any{"account": session.reply.Account, body: definition})
	if err != nil {
		panic("login account encoding failed")
	}
	defer clear(raw)
	capture := &loginWriteCapture{header: make(http.Header)}
	request := (&http.Request{Method: http.MethodPost, URL: &url.URL{Path: path}}).WithContext(context.WithoutCancel(ctx))
	_, result := h.writeAccountGuarded(capture, request, raw, baseline)
	h.logins.mu.Lock()
	defer h.logins.mu.Unlock()
	if result == "applied" {
		plan = httpsend.Redact(plan, contract.NewCredential([]byte(proxy)))
		session.reply.PlanType = &plan
		h.finishLogin(session, "done", "")
		return
	}
	if result == "reload_timeout" || result == "reload_unavailable" {
		result = "write_uncertain"
	}
	if session.relogin != nil && result == "account_not_found" {
		result = "account_changed"
	}
	h.finishLogin(session, "failed", result)
}

type loginWriteCapture struct {
	header http.Header
	status int
}

func (w *loginWriteCapture) Header() http.Header         { return w.header }
func (w *loginWriteCapture) WriteHeader(status int)      { w.status = status }
func (w *loginWriteCapture) Write(b []byte) (int, error) { return len(b), nil }
