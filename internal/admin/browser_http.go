package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	maxStrictBody        = 64 * 1024
	adminBodyReadTimeout = 30 * time.Second
)

func (h *Handler) bodyTimeout() time.Duration {
	if h != nil && h.bodyReadTimeout > 0 {
		return h.bodyReadTimeout
	}
	return adminBodyReadTimeout
}

func (h *Handler) readBoundedBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	var rc *http.ResponseController
	deadlineSet := false
	if w != nil {
		rc = http.NewResponseController(w)
		deadlineSet = rc.SetReadDeadline(time.Now().Add(h.bodyTimeout())) == nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	if int64(len(raw)) > limit {
		return raw, nil
	}
	if deadlineSet {
		_ = rc.SetReadDeadline(time.Time{})
	}
	return raw, nil
}

func (h *Handler) emptyBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	var rc *http.ResponseController
	deadlineSet := false
	if w != nil {
		rc = http.NewResponseController(w)
		deadlineSet = rc.SetReadDeadline(time.Now().Add(h.bodyTimeout())) == nil
	}
	var one [1]byte
	_, err := io.ReadFull(r.Body, one[:])
	if !errors.Is(err, io.EOF) {
		return false
	}
	if deadlineSet {
		_ = rc.SetReadDeadline(time.Time{})
	}
	return true
}

type BrowserConfig struct {
	Page           http.Handler
	TrustedProxies []netip.Prefix
}

func (h *Handler) ConfigureBrowser(c BrowserConfig) {
	h.page = c.Page
	h.proxies = c.TrustedProxies
}

func (h *Handler) strictFields(w http.ResponseWriter, r *http.Request, required []string, optional ...string) (map[string]json.RawMessage, bool) {
	raw, err := h.readBoundedBody(w, r, maxStrictBody)
	if err != nil || len(raw) > maxStrictBody || !utf8.Valid(raw) || !uniqueJSON(raw) {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	for name := range fields {
		if !slices.Contains(required, name) && !slices.Contains(optional, name) {
			return nil, false
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return nil, false
		}
	}
	return fields, true
}

func (h *Handler) strictStrings(w http.ResponseWriter, r *http.Request, names ...string) (map[string]string, bool) {
	fields, ok := h.strictFields(w, r, names)
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		var value string
		if json.Unmarshal(fields[name], &value) != nil || value == "" {
			return nil, false
		}
		out[name] = value
	}
	return out, true
}

func isBrowserRoute(path string) bool {
	return path == bootstrapPath || path == signInPath || path == signOutPath
}

func (h *Handler) browserRoute(w http.ResponseWriter, r *http.Request, a access) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method_not_allowed")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		writeError(w, 400, "bad_request")
		return
	}
	switch r.URL.Path {
	case bootstrapPath:
		h.bootstrap(w, r, a)
	case signInPath:
		h.signIn(w, r, a)
	default:
		h.signOut(w, r, a)
	}
}

func (h *Handler) beforeInitialization(w http.ResponseWriter, r *http.Request, a access) {
	switch r.URL.Path {
	case bootstrapPath:
		h.browserRoute(w, r, a)
	case capabilitiesPath:
		if r.Method != http.MethodGet {
			writeError(w, 405, "method_not_allowed")
			return
		}
		if _, ok := readQuery(r, nil); !ok || !h.emptyBody(w, r) {
			writeError(w, 400, "bad_request")
			return
		}
		writeJSON(w, 200, map[string]bool{"initialized": false})
	default:
		h.refuse(w, a.now, 503, "admin_uninitialized")
	}
}

func (h *Handler) signOut(w http.ResponseWriter, r *http.Request, a access) {
	tokens, _ := sessionCookies(r)
	for _, token := range tokens {
		h.sessions.remove(token)
	}
	setSessionCookie(w, "", a.secure)
	h.count("sign_out")
	writeJSON(w, 200, map[string]string{"result": "signed_out"})
}

func (h *Handler) bootstrapAllowed(w http.ResponseWriter, a access, token string) bool {
	err := h.store.CheckBootstrap(token, a.now)
	if errors.Is(err, store.ErrAlreadyInitialized) {
		writeError(w, 409, "already_initialized")
		return false
	}
	return h.judge(w, a, err == nil, "invalid_bootstrap_token")
}

func (h *Handler) bootstrap(w http.ResponseWriter, r *http.Request, a access) {
	if h.store.Initialized() {
		writeError(w, 409, "already_initialized")
		return
	}
	input, ok := h.strictStrings(w, r, "bootstrap_token", "username", "password")
	if !ok || store.ValidateUsername(input["username"]) != nil || store.ValidatePassword(input["password"]) != nil {
		writeError(w, 400, "bad_request")
		return
	}
	a.now = h.now()
	if !h.bootstrapAllowed(w, a, input["bootstrap_token"]) {
		return
	}
	release, ok := h.hashSlot(r.Context())
	if !ok {
		h.busy(w)
		return
	}
	defer release()
	a.now = h.now()
	if !h.bootstrapAllowed(w, a, input["bootstrap_token"]) {
		return
	}
	hash, err := store.HashPassword(input["password"])
	if err != nil {
		h.log.Error("management password hashing failed", "err", err)
		writeError(w, 500, "internal_error")
		return
	}
	a.now = h.now()
	user, err := h.store.BootstrapWithHash(input["bootstrap_token"], input["username"], hash, a.now)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrAlreadyInitialized):
		writeError(w, 409, "already_initialized")
		return
	case errors.Is(err, store.ErrBootstrapExpired), errors.Is(err, store.ErrInvalidBootstrapToken):
		h.judge(w, a, false, "invalid_bootstrap_token")
		return
	default:
		h.log.Error("management initialization failed", "err", err)
		writeError(w, 500, "internal_error")
		return
	}
	h.count("bootstrap_succeeded")
	h.log.Info("management operation", append([]any{"operation", "bootstrap", "peer", r.RemoteAddr, "result", "initialized"}, auditAttrs(store.AuditActor{UserID: user.ID, AuthMethod: store.AuthBootstrap})...)...)
	writeJSON(w, 200, map[string]any{"result": "initialized", "actor": user.Actor()})
}

func (h *Handler) checkSignIn(username, password string, user *store.User) (bool, error) {
	found, known := h.store.UserByUsername(username)
	if !known || found.Status != store.UserActive {
		store.DummyVerifyPassword(password)
		return false, nil
	}
	*user = found
	return store.VerifyPassword(password, found.PasswordHash) //nolint:wrapcheck
}

func (h *Handler) signIn(w http.ResponseWriter, r *http.Request, a access) {
	input, ok := h.strictStrings(w, r, "username", "password")
	if !ok || store.ValidatePassword(input["password"]) != nil {
		writeError(w, 400, "bad_request")
		return
	}
	username := normalizeUsername(input["username"])
	var user store.User
	switch h.attemptPassword(w, r, a, passwordAttempt{username: username, signIn: true, check: func() (bool, error) {
		return h.checkSignIn(username, input["password"], &user)
	}}) {
	case attemptAnswered:
		return
	case attemptMismatched:
		writeError(w, 401, "unauthorized")
		return
	case attemptMatched:
	}
	token, expires, err := h.sessions.create(user, h.now())
	if err != nil {
		h.log.Error("management session token failed")
		writeError(w, 500, "internal_error")
		return
	}
	setSessionCookie(w, token, a.secure)
	h.count("sign_in_succeeded")
	h.log.Info("management operation", append([]any{"operation", "sign_in", "peer", r.RemoteAddr, "result", "signed_in"}, auditAttrs(store.AuditActor{UserID: user.ID, AuthMethod: store.AuthSession})...)...)
	writeJSON(w, 200, map[string]any{"result": "signed_in", "expires_at": expires.UTC().Format(time.RFC3339), "must_change_password": user.MustChangePassword})
}
