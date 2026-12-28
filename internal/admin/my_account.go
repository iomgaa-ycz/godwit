package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

type tokenItem struct {
	ID          string            `json:"id"`
	Prefix      string            `json:"prefix"`
	Name        string            `json:"name"`
	Permissions []string          `json:"permissions"`
	CreatedAt   time.Time         `json:"created_at"`
	ExpiresAt   *time.Time        `json:"expires_at"`
	Status      store.TokenStatus `json:"status"`
}

func tokenView(m store.TokenMeta) tokenItem {
	return tokenItem{ID: m.ID, Prefix: m.Prefix, Name: m.Name, Permissions: m.Permissions, CreatedAt: m.CreatedAt, ExpiresAt: m.ExpiresAt, Status: m.Status}
}

func (h *Handler) recordOwnWrite(r *http.Request, who principal, operation, target, result string) {
	h.count("write_" + result)
	attrs := []any{"operation", operation, "peer", r.RemoteAddr, "result", result}
	if target != "" {
		attrs = append(attrs, "target_token_id", target)
	}
	h.log.Info("management operation", append(attrs, who.attrs()...)...)
}

func (h *Handler) readMyTokens(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	items := []tokenItem{}
	for _, m := range h.store.ListTokens(args.who.user.ID, h.now()) {
		items = append(items, tokenView(m))
	}
	writeJSON(w, 200, map[string]any{"tokens": items})
}

type tokenRequest struct {
	name        string
	permissions []string
	expires     *time.Time
}

func (h *Handler) readTokenRequest(w http.ResponseWriter, r *http.Request) (tokenRequest, bool) {
	fields, ok := h.strictFields(w, r, []string{"name"}, "permissions", "expires_at")
	if !ok {
		return tokenRequest{}, false
	}
	var out tokenRequest
	if json.Unmarshal(fields["name"], &out.name) != nil {
		return tokenRequest{}, false
	}
	if raw, given := fields["permissions"]; given && json.Unmarshal(raw, &out.permissions) != nil {
		return tokenRequest{}, false
	}
	if raw, given := fields["expires_at"]; given {
		var text *string
		if json.Unmarshal(raw, &text) != nil {
			return tokenRequest{}, false
		}
		if text != nil {
			at, err := time.Parse(time.RFC3339, *text)
			if err != nil || !strings.HasSuffix(*text, "Z") {
				return tokenRequest{}, false
			}
			out.expires = &at
		}
	}
	return out, true
}

func (h *Handler) createMyToken(w http.ResponseWriter, r *http.Request, args routeArgs) {
	result, target := "bad_request", ""
	defer func() { h.recordOwnWrite(r, args.who, "create_my_token", target, result) }()
	input, ok := h.readTokenRequest(w, r)
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	now := h.now()
	plaintext, meta, err := h.store.CreateTokenChecked(args.who.user.ID, input.name, input.permissions, input.expires, args.who.actor(), now, func(u store.User) error {
		if !h.sessionStillLive(args.who, now) || !args.who.session.matches(u) || u.MustChangePassword {
			return store.ErrSessionInvalidated
		}
		return nil
	})
	switch {
	case err == nil:
	case errors.Is(err, store.ErrInvalidTokenName), errors.Is(err, store.ErrInvalidPermissions), errors.Is(err, store.ErrInvalidExpiry):
		writeError(w, 400, "bad_request")
		return
	case errors.Is(err, store.ErrUserNotFound), errors.Is(err, store.ErrSessionInvalidated):
		result = "unauthorized"
		setSessionCookie(w, "", args.access.secure)
		writeError(w, 401, "unauthorized")
		return
	default:
		result = "internal_error"
		h.log.Error("management token issue failed", "err", err)
		writeError(w, 500, "internal_error")
		return
	}
	result, target = "token_created", meta.ID
	writeJSON(w, 200, map[string]any{"token": plaintext, "item": tokenView(meta)})
}

func (h *Handler) revokeMyToken(w http.ResponseWriter, r *http.Request, args routeArgs) {
	result, target := "bad_request", ""
	defer func() { h.recordOwnWrite(r, args.who, "revoke_my_token", target, result) }()
	input, ok := h.strictStrings(w, r, "id")
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	now := h.now()
	meta, err := h.store.RevokeTokenChecked(args.who.user.ID, input["id"], args.who.actor(), now, func(u store.User, caller *store.TokenMeta) error {
		return h.verifyPrincipalState(args.who, u, caller, "auth.manage_own_tokens", now)
	})
	switch {
	case err == nil:
	case errors.Is(err, store.ErrSessionInvalidated):
		result = "unauthorized"
		if args.who.method == store.AuthSession {
			setSessionCookie(w, "", args.access.secure)
		}
		writeError(w, 401, "unauthorized")
		return
	case errors.Is(err, errPasswordChangeRequired):
		result = "password_change_required"
		writeError(w, 403, "password_change_required")
		return
	case errors.Is(err, errPermissionRevoked):
		result = "forbidden"
		writeError(w, 403, "forbidden")
		return
	case errors.Is(err, store.ErrTokenNotFound):
		result = "not_found"
		writeError(w, 404, "not_found")
		return
	default:
		result = "internal_error"
		h.log.Error("management token revocation failed", "err", err)
		writeError(w, 500, "internal_error")
		return
	}
	result, target = "token_revoked", meta.ID
	writeJSON(w, 200, map[string]string{"id": meta.ID, "result": "revoked"})
}

var errStaleSession = errors.New("the session no longer matches the stored user")

func (h *Handler) replacePassword(who principal, current, next string) (bool, error) {
	user, known := h.store.UserByID(who.user.ID)
	if !known || !who.session.matches(user) {
		return false, errStaleSession
	}
	ok, err := store.VerifyPassword(current, user.PasswordHash)
	if err != nil || !ok {
		return false, err //nolint:wrapcheck
	}
	hash, err := store.HashPassword(next)
	if err != nil {
		return false, err //nolint:wrapcheck
	}
	h.passwordMu.Lock()
	defer h.passwordMu.Unlock()
	if user, known = h.store.UserByID(who.user.ID); !known || !who.session.matches(user) {
		return false, errStaleSession
	}
	if _, err := h.store.ChangeOwnPasswordWithHash(user.ID, hash, who.actor(), h.now()); err != nil {
		return false, err //nolint:wrapcheck
	}
	h.sessions.revokeUser(user.ID)
	return true, nil
}

func (h *Handler) changeMyPassword(w http.ResponseWriter, r *http.Request, args routeArgs) {
	who, result := args.who, "bad_request"
	defer func() { h.recordOwnWrite(r, who, "change_my_password", "", result) }()
	input, ok := h.strictStrings(w, r, "current_password", "new_password")
	if !ok || store.ValidatePassword(input["current_password"]) != nil || store.ValidatePassword(input["new_password"]) != nil || input["current_password"] == input["new_password"] {
		writeError(w, 400, "bad_request")
		return
	}
	stale := false
	outcome := h.attemptPassword(w, r, args.access, passwordAttempt{
		username: who.user.Username,
		serial:   who.session.serial,
		alive: func() bool {
			entry, live := h.sessions.find(who.token, h.now())
			if live = live && entry == who.session; !live {
				setSessionCookie(w, "", args.access.secure)
			}
			return live
		},
		check: func() (bool, error) {
			matched, err := h.replacePassword(who, input["current_password"], input["new_password"])
			stale = errors.Is(err, errStaleSession)
			if stale {
				return true, nil
			}
			if err == nil && !matched && !h.sessions.recordFailure(who.token) {
				setSessionCookie(w, "", args.access.secure)
			}
			return matched, err
		},
	})
	switch {
	case outcome == attemptAnswered:
		result = "password_attempt_refused"
	case stale:
		result = "unauthorized"
		setSessionCookie(w, "", args.access.secure)
		writeError(w, 401, "unauthorized")
	case outcome == attemptMismatched:
		result = "invalid_current_password"
		writeError(w, 401, "invalid_current_password")
	default:
		result = "password_changed"
		setSessionCookie(w, "", args.access.secure)
		writeJSON(w, 200, map[string]string{"result": "password_changed"})
	}
}
