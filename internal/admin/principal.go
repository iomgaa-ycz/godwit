package admin

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

var (
	errPasswordChangeRequired = errors.New("password change required")
	errPermissionRevoked      = errors.New("permission revoked")
)

type principal struct {
	user        store.User
	permissions []string
	method      store.AuthMethod
	tokenID     string
	token       string
	session     *session
}

func (p principal) actor() store.AuditActor {
	return store.AuditActor{UserID: p.user.ID, AuthMethod: p.method, TokenID: p.tokenID}
}

func (p principal) attrs() []any {
	return auditAttrs(p.actor())
}

func auditAttrs(a store.AuditActor) []any {
	attrs := []any{"actor_user_id", a.UserID, "auth_method", string(a.AuthMethod)}
	if a.TokenID != "" {
		attrs = append(attrs, "token_id", a.TokenID)
	}
	return attrs
}

func (h *Handler) credentials(w http.ResponseWriter, r *http.Request, a access) (principal, bool) {
	if hasBrowserHeaders(r.Header) {
		return h.sessionPrincipal(w, r, a)
	}
	return h.tokenPrincipal(w, r, a)
}

func (h *Handler) sessionPrincipal(w http.ResponseWriter, r *http.Request, a access) (principal, bool) {
	tokens, _ := sessionCookies(r)
	if len(tokens) == 0 {
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	token := tokens[0]
	entry, ok := h.sessions.find(token, a.now)
	if !ok {
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	user, known := h.store.UserByID(entry.userID)
	if !known || !entry.matches(user) {
		h.sessions.remove(token)
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	if !h.sessions.renew(token, a.now) {
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	setSessionCookie(w, token, a.secure)
	return principal{user: user, permissions: store.RolePermissions(user.Role), method: store.AuthSession, token: token, session: entry}, true
}

func (h *Handler) tokenPrincipal(w http.ResponseWriter, r *http.Request, a access) (principal, bool) {
	scheme, rest, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	found := h.store.LookupToken(strings.TrimSpace(rest), a.now)
	if found.Known && !found.Active {
		return principal{}, h.refuse(w, a.now, 401, "unauthorized")
	}
	if !h.judge(w, a, found.Active, "invalid_token") {
		return principal{}, false
	}
	return principal{user: found.User, permissions: found.EffectivePermissions, method: store.AuthAdminToken, tokenID: found.Token.ID}, true
}

func mayWhileChangingPassword(p principal, r *http.Request) bool {
	if p.method != store.AuthSession {
		return false
	}
	return r.Method == http.MethodGet && r.URL.Path == capabilitiesPath || r.Method == http.MethodPost && r.URL.Path == myPasswordPath
}

func (h *Handler) sessionStillLive(who principal, now time.Time) bool {
	if who.method != store.AuthSession || who.session == nil {
		return false
	}
	entry, ok := h.sessions.find(who.token, now)
	return ok && entry == who.session
}

func (h *Handler) verifyPrincipalState(who principal, u store.User, caller *store.TokenMeta, permission string, now time.Time) error {
	if u.Status != store.UserActive {
		return store.ErrSessionInvalidated
	}
	switch who.method {
	case store.AuthSession:
		if !h.sessionStillLive(who, now) || !who.session.matches(u) {
			return store.ErrSessionInvalidated
		}
		if u.MustChangePassword {
			return errPasswordChangeRequired
		}
		if permission != "" && !slices.Contains(store.RolePermissions(u.Role), permission) {
			return errPermissionRevoked
		}
		return nil
	case store.AuthAdminToken:
		if caller == nil || caller.Status != store.TokenActive {
			return store.ErrSessionInvalidated
		}
		if u.MustChangePassword {
			return errPasswordChangeRequired
		}
		if permission != "" && !slices.Contains(store.EffectivePermissions(caller.Permissions, u.Role), permission) {
			return errPermissionRevoked
		}
		return nil
	default:
		return nil
	}
}

func (h *Handler) recheckPrincipal(w http.ResponseWriter, a access, who principal, permission string) (string, bool) {
	now := h.now()
	switch who.method {
	case store.AuthSession:
		user, known := h.store.UserByID(who.user.ID)
		if !known || !h.sessionStillLive(who, now) || !who.session.matches(user) {
			setSessionCookie(w, "", a.secure)
			writeError(w, 401, "unauthorized")
			return "unauthorized", false
		}
		if user.MustChangePassword {
			writeError(w, 403, "password_change_required")
			return "password_change_required", false
		}
		if permission != "" && !slices.Contains(store.RolePermissions(user.Role), permission) {
			writeError(w, 403, "forbidden")
			return "forbidden", false
		}
		return "", true
	case store.AuthAdminToken:
		lk := h.store.TokenByID(who.tokenID, now)
		if !lk.Active {
			writeError(w, 401, "unauthorized")
			return "unauthorized", false
		}
		if lk.User.MustChangePassword {
			writeError(w, 403, "password_change_required")
			return "password_change_required", false
		}
		if permission != "" && !slices.Contains(lk.EffectivePermissions, permission) {
			writeError(w, 403, "forbidden")
			return "forbidden", false
		}
		return "", true
	default:
		return "", true
	}
}
