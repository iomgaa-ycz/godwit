package admin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/redact"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

type Backend interface {
	AdminAccounts(time.Time) []engine.AdminAccount
	AdminCounters() map[hook.Key]uint64
	ClearCooldown(string) (account.ClearedCooldown, *breaker.Status, error)
	ResetBreaker(string) (reset bool, current *breaker.Status, err error)
	AdminCallDetails(context.Context, time.Time) ([]ledgerapi.AdminCallDetail, error)
	AdminMeasures() []ledgerapi.AdminCallKindMeasures
	ProcessStart() time.Time
	HostEvidence() ledgerapi.HostEvidence
	WatchLive() engine.LiveWatch
}
type (
	Restorer interface {
		Restore(string) (engine.ManualResult, error)
	}

	Reloader interface {
		Reload(context.Context) (watcher.ReloadResult, error)
	}

	RequestedReloader interface {
		ReloadRequested(context.Context) (watcher.ReloadResult, error)
	}
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Error("management response encoding failed")
		status = 500
		b = []byte(`{"error":{"code":"internal_error","message":"Internal Server Error"}}`)
	}
	if err := sendBody(w, status, "application/json", append(b, '\n')); err != nil {
		slog.Debug("management response write failed")
	}
}

func writeJSONUnlessCancelled(ctx context.Context, w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		writeJSON(w, status, v)
		return
	}
	if err := sendBody(w, status, "application/json", append(b, '\n')); err != nil {
		slog.Debug("management response write failed")
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": http.StatusText(status)}})
}

func securityHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Content-Security-Policy", "frame-ancestors 'none'")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	securityHeaders(w)
	api := r.URL.Path == "/admin/v1" || strings.HasPrefix(r.URL.Path, "/admin/v1/")
	if api {
		w.Header().Set("Cache-Control", "no-store")
	}
	if acceptsGzip(r) {
		w = gzipWriter{w}
	}
	defer func() {
		if recover() != nil {
			h.count("internal_error")
			h.log.Error("management handler panicked")
			writeError(w, 500, "internal_error")
		}
	}()
	a, ok := h.admit(w, r, api)
	if !ok {
		return
	}
	if !api {
		if h.page == nil {
			http.NotFound(w, r)
			return
		}
		h.page.ServeHTTP(w, r)
		return
	}
	if !h.store.Initialized() {
		h.beforeInitialization(w, r, a)
		return
	}
	if isBrowserRoute(r.URL.Path) {
		h.browserRoute(w, r, a)
		return
	}
	who, ok := h.credentials(w, r, a)
	if !ok {
		return
	}
	if who.user.MustChangePassword && !mayWhileChangingPassword(who, r) {
		h.refuse(w, a.now, 403, "password_change_required")
		return
	}
	rt, args, status := h.routes.match(r.Method, r.URL.EscapedPath())
	switch status {
	case http.StatusNotFound:
		writeError(w, 404, "not_found")
		return
	case http.StatusMethodNotAllowed:
		writeError(w, 405, "method_not_allowed")
		return
	}
	if rt.BrowserOnly && who.method != store.AuthSession {
		h.refuse(w, a.now, 403, "browser_session_required")
		return
	}
	if !rt.Open && !slices.Contains(who.permissions, rt.Permission) {
		h.refuse(w, a.now, 403, "forbidden")
		return
	}
	values := queryValues{}
	if rt.Method == http.MethodGet {
		var ok bool
		if values, ok = readQuery(r, rt.Query); !ok || !h.emptyBody(w, r) {
			writeError(w, 400, "bad_request")
			return
		}
	}
	rt.Handle(h, w, r, routeArgs{path: args, query: values, access: a, who: who, permission: rt.Permission})
}

func (h *Handler) readAccounts(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	now := h.now()
	writeJSON(w, 200, map[string]any{"accounts": h.accountViews(h.backend.AdminAccounts(now), now), "discovery_storage": h.discoveryStorage(), "snapshot_at": snapshotTime(now)})
}

func (h *Handler) readPresets(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	writeJSON(w, 200, map[string]any{"presets": presets()})
}

func (h *Handler) readCounters(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	writeJSON(w, 200, map[string]any{"counters": countersJSON(h.backend.AdminCounters())})
}

func (h *Handler) write(w http.ResponseWriter, r *http.Request, args routeArgs) {
	result := "bad_request"
	id := ""
	defer func() {
		h.count("write_" + result)
		if strings.HasPrefix(r.URL.Path, "/admin/v1/codex/login/") {
			return
		}
		h.log.Info("management operation", append([]any{"operation", r.URL.Path, "account", redact.ManagementSecrets(id), "peer", r.RemoteAddr, "result", result}, args.who.attrs()...)...)
	}()
	raw, err := h.readBoundedBody(w, r, 64*1024)
	if err != nil || len(raw) > 64*1024 {
		writeError(w, 400, "bad_request")
		return
	}
	if code, ok := h.recheckPrincipal(w, args.access, args.who, args.permission); !ok {
		result = code
		return
	}
	if strings.HasPrefix(r.URL.Path, "/admin/v1/codex/login/") {
		id, result = h.loginOperation(w, r, raw, args.who)
		return
	}
	if r.URL.Path == "/admin/v1/accounts/create" || r.URL.Path == "/admin/v1/accounts/update" || r.URL.Path == "/admin/v1/accounts/delete" {
		id, result = h.writeAccount(w, r, raw)
		return
	}
	if r.URL.Path == "/admin/v1/reload" {
		reply, err := h.requestedReload(r.Context())
		if err != nil {
			_, result = failReload(w, "", err)
			return
		}
		result = "reloaded"
		writeJSON(w, 200, reply)
		return
	}
	var body struct {
		Account string `json:"account"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Account == "" {
		writeError(w, 400, "bad_request")
		return
	}
	id = body.Account
	if r.URL.Path == "/admin/v1/accounts/refresh-models" {
		result = h.refreshModels(r.Context(), w, id)
		return
	}
	if r.URL.Path == "/admin/v1/accounts/clear-cooldown" {
		cleared, b, err := h.backend.ClearCooldown(id)
		if err != nil {
			result = operationError(w, err)
			return
		}
		result = "cleared"
		status := breakerJSON(b)
		writeJSON(w, 200, map[string]any{"account": id, "cleared": map[string]any{"account_cooldown": !cleared.Until.IsZero(), "model_cooldowns": cleared.Models}, "remaining": map[string]any{"credential_locked": cleared.CredentialLocked, "breaker": status.State, "breaker_open_until": status.OpenUntil}})
		return
	}
	if r.URL.Path == "/admin/v1/accounts/reset-breaker" {
		result = h.resetBreaker(w, id)
		return
	}
	reply, err := h.manual.Restore(id)
	if err != nil {
		result = operationError(w, err)
		return
	}
	result = reply.Result
	writeJSON(w, 200, map[string]any{"account": id, "result": reply.Result, "quota": quotaJSON(normalizeQuota(reply.Quota, h.now()))})
}

func (h *Handler) discoveryStorage() string {
	if h.writes.DiscoveryDir {
		return "file"
	}
	return "memory"
}

func (h *Handler) refreshModels(ctx context.Context, w http.ResponseWriter, id string) string {
	if h.writes.Discovery == nil {
		writeError(w, 503, "discovery_unavailable")
		return "discovery_unavailable"
	}
	outcome, err := h.writes.Discovery.Refresh(ctx, id)
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return "cancelled"
	}
	switch {
	case err == nil:
	case errors.Is(err, account.ErrUnknownAccount):
		writeError(w, 404, "account_not_found")
		return "account_not_found"
	case errors.Is(err, account.ErrTemplateAccount):
		writeError(w, 400, "template_account")
		return "template_account"
	case errors.Is(err, engine.ErrDiscoveryUnsupported):
		writeError(w, 400, "discovery_unsupported")
		return "discovery_unsupported"
	case errors.Is(err, engine.ErrDiscoveryInProgress):
		writeError(w, 409, "discovery_in_progress")
		return "discovery_in_progress"
	case errors.Is(err, engine.ErrDiscoveryUnavailable):
		writeError(w, 503, "discovery_unavailable")
		return "discovery_unavailable"
	default:
		h.log.Error("model list refresh failed", "account", id, "error", err)
		writeError(w, 500, "internal_error")
		return "internal_error"
	}
	switch outcome.Discarded {
	case "":
	case engine.DiscoveryDiscardedAccountGone:
		writeError(w, 404, "account_not_found")
		return "account_not_found"
	case engine.DiscoveryDiscardedIdentityMoved:
		writeError(w, 409, "generation_changed")
		return "generation_changed"
	case engine.DiscoveryDiscardedShuttingDown:
		writeError(w, 503, "discovery_unavailable")
		return "discovery_unavailable"
	default:
		h.log.Error("model list refresh discarded", "account", id, "discarded", outcome.Discarded)
		writeError(w, 500, "internal_error")
		return "internal_error"
	}
	if outcome.Discovery == nil {
		h.log.Error("model list refresh returned no status", "account", id)
		writeError(w, 404, "account_not_found")
		return "account_not_found"
	}
	writeJSON(w, 200, map[string]any{"account": id, "result": outcome.Result, "discovery": discoveryJSON(outcome.Discovery)})
	return outcome.Result
}

func operationError(w http.ResponseWriter, err error) string {
	code, status := "internal_error", 500
	switch {
	case errors.Is(err, account.ErrUnknownAccount):
		code, status = "account_not_found", 404
	case errors.Is(err, account.ErrTemplateAccount):
		code, status = "template_account", 400
	case errors.Is(err, account.ErrStaleAccount):
		code, status = "generation_changed", 409
	case errors.Is(err, engine.ErrRestoreUnsupported):
		code, status = "restore_unsupported", 400
	case errors.Is(err, engine.ErrRestoreInProgress):
		code, status = "restore_in_progress", 409
	case errors.Is(err, engine.ErrRestoreUnavailable):
		code, status = "restore_unavailable", 503
	}
	writeError(w, status, code)
	return code
}
