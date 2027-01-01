package admin

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

type TeamConfig struct {
	Projects   ProjectRuntime
	SourceTags authapi.AccountSourceTags
}

func (c TeamConfig) apply(h *Handler) { h.team = c }

func (h *Handler) sourceTags() map[string][]string {
	if h.team.SourceTags == nil {
		return nil
	}
	return h.team.SourceTags.AccountSourceTags().ByAccount
}

func sortedNames(names []string) []string {
	out := append([]string{}, names...)
	slices.Sort(out)
	return out
}

var (
	errBadRequest          = errors.New("the request is invalid")
	errHashBusy            = errors.New("password hashing is busy")
	errConfigReadOnly      = errors.New("it is written in the configuration file")
	errTeamUnwired         = errors.New("team management dependencies are not configured")
	errPricingUnavailable  = errors.New("no enabled pricing plugin takes price overrides")
	errPriceNotConvertible = errors.New("the price cannot be converted to the accounting currency")
)

type teamCall struct {
	args   routeArgs
	fields map[string]json.RawMessage
	now    time.Time
	actor  store.AuditActor
	target string
}

type teamAction func(*Handler, context.Context, *teamCall) (any, error)

func (h *Handler) recheckedActor(who principal, permission string) store.AuditActor {
	actor := who.actor()
	actor.Recheck = func(caller store.User, token *store.TokenMeta) error {
		return h.verifyPrincipalState(who, caller, token, permission, h.now())
	}
	return actor
}

func teamWrite(operation string, required, optional []string, act teamAction) routeHandler {
	return func(h *Handler, w http.ResponseWriter, r *http.Request, args routeArgs) {
		result, call := "bad_request", &teamCall{args: args}
		defer func() { h.recordTeamWrite(r, args.who, operation, call.target, result) }()
		var ok bool
		if call.fields, ok = h.strictFields(w, r, required, optional...); !ok {
			writeError(w, 400, "bad_request")
			return
		}
		if code, ok := h.recheckPrincipal(w, args.access, args.who, args.permission); !ok {
			result = code
			return
		}
		call.now, call.actor = h.now(), h.recheckedActor(args.who, args.permission)
		answer, err := act(h, r.Context(), call)
		if err != nil {
			result = h.teamError(w, args, operation, err)
			return
		}
		result = "succeeded"
		writeJSON(w, 200, answer)
	}
}

func (h *Handler) recordTeamWrite(r *http.Request, who principal, operation, target, result string) {
	h.count("write_" + result)
	attrs := []any{"operation", operation, "peer", r.RemoteAddr, "result", result}
	if target != "" {
		attrs = append(attrs, "target", redact.ManagementSecrets(target))
	}
	h.log.Info("management operation", append(attrs, who.attrs()...)...)
}

func (h *Handler) teamError(w http.ResponseWriter, args routeArgs, operation string, err error) string {
	status, code := teamFailure(err)
	switch {
	case errors.Is(err, errHashBusy):
		h.busy(w)
		return code
	case errors.Is(err, store.ErrSessionInvalidated) && args.who.method == store.AuthSession:
		setSessionCookie(w, "", args.access.secure)
	case status == 500:
		h.log.Error("management team operation failed", "operation", operation, "err", err)
	}
	writeError(w, status, code)
	return code
}

func isAny(err error, targets ...error) bool {
	return slices.ContainsFunc(targets, func(target error) bool { return errors.Is(err, target) })
}

func teamFailure(err error) (status int, code string) {
	code, status = "internal_error", 500
	switch {
	case errors.Is(err, errHashBusy):
		code, status = "auth_busy", 503
	case errors.Is(err, store.ErrSessionInvalidated):
		code, status = "unauthorized", 401
	case errors.Is(err, errPasswordChangeRequired):
		code, status = "password_change_required", 403
	case errors.Is(err, errBudgetsUnavailable):
		code, status = "budgets_unavailable", 503
	case isAny(err, store.ErrBudgetPricingMissing, errPricingUnavailable):
		code, status = "pricing_unavailable", 503
	case isAny(err, errPermissionRevoked, errBudgetForbidden):
		code, status = "forbidden", 403
	case isAny(err, store.ErrNameConflict, store.ErrUserExists):
		code, status = "name_conflict", 409
	case errors.Is(err, store.ErrLastAdminProtected):
		code, status = "last_admin_protected", 409
	case errors.Is(err, errConfigReadOnly):
		code, status = "config_read_only", 409
	case errors.Is(err, store.ErrUserNotDisabled):
		code, status = "user_not_disabled", 409
	case errors.Is(err, store.ErrKeyNotActive):
		code, status = "key_not_active", 409
	case errors.Is(err, store.ErrKeyLimitExceeded):
		code, status = "key_limit_exceeded", 409
	case errors.Is(err, store.ErrTooManyBudgets):
		code, status = "too_many_budgets", 409
	case errors.Is(err, store.ErrTooManyPriceOverrides):
		code, status = "too_many_overrides", 409
	case errors.Is(err, store.ErrRevisionConflict):
		code, status = "revision_conflict", 409
	case isAny(err, store.ErrKeyRateLimited, store.ErrBudgetRateLimited):
		code, status = "rate_limited", 429
	case errors.Is(err, store.ErrKeyDepthExceeded):
		code, status = "key_depth_exceeded", 400
	case isAny(err, store.ErrInvalidScope, store.ErrKeyWidened):
		code, status = "invalid_scope", 400
	case errors.Is(err, errPriceNotConvertible):
		code, status = "price_not_convertible", 400
	case errors.Is(err, account.ErrUnknownAccount):
		code, status = "account_not_found", 404
	case isAny(err, store.ErrUserNotFound, store.ErrGroupNotFound, store.ErrProjectNotFound, store.ErrMembershipNotFound, store.ErrKeyNotFound, store.ErrBudgetNotFound, store.ErrPriceOverrideNotFound):
		code, status = "not_found", 404
	case isAny(err, errBadRequest, store.ErrInvalidUsername, store.ErrInvalidPassword, store.ErrInvalidRole, store.ErrInvalidSourceAccess, store.ErrInvalidModelAccess,
		store.ErrExtraAccessForbidden, store.ErrInvalidGroup, store.ErrInvalidProjectName, store.ErrInvalidProject, store.ErrInvalidKeyName, store.ErrInvalidKeyAccess,
		store.ErrInvalidExpiry, store.ErrSamePassword, store.ErrAuditEventTooLarge):
		code, status = "bad_request", 400
	}
	return status, code
}

var rejectNull = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, _ any) error {
	if dec.PeekKind() == 'n' {
		return errBadRequest
	}
	return errors.ErrUnsupported
}))

func decodeField[T any](fields map[string]json.RawMessage, name string, into *T) error {
	raw, given := fields[name]
	if !given {
		return nil
	}
	var value T
	if err := jsonv2.Unmarshal(raw, &value, jsonv2.RejectUnknownMembers(true), rejectNull); err != nil {
		return errBadRequest
	}
	*into = value
	return nil
}

func decodeNullable[T any](fields map[string]json.RawMessage, name string, into *T) error {
	if raw, given := fields[name]; given && string(raw) == "null" {
		*into = *new(T)
		return nil
	}
	return decodeField(fields, name, into)
}

func (c *teamCall) text(name string) (string, error) {
	var value string
	if err := decodeField(c.fields, name, &value); err != nil || value == "" {
		return "", errBadRequest
	}
	return value, nil
}

func (c *teamCall) changedText(name string) (string, error) {
	if len(c.fields) < 2 {
		return "", errBadRequest
	}
	return c.text(name)
}

func parseExpiry(raw json.RawMessage) (*time.Time, error) {
	var text *string
	if json.Unmarshal(raw, &text) != nil {
		return nil, errBadRequest
	}
	if text == nil {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339, *text)
	if err != nil || !strings.HasSuffix(*text, "Z") {
		return nil, errBadRequest
	}
	return &at, nil
}

type sourceAccessView struct {
	All        bool     `json:"all"`
	SourceTags []string `json:"source_tags"`
	Accounts   []string `json:"accounts"`
}

type modelAccessView struct {
	All    bool     `json:"all"`
	Models []string `json:"models"`
}

func sourceAccessJSON(a *store.SourceAccess) *sourceAccessView {
	if a == nil {
		return nil
	}
	return &sourceAccessView{All: a.All, SourceTags: nonNilStrings(a.SourceTags), Accounts: nonNilStrings(a.Accounts)}
}

func modelAccessJSON(a *store.ModelAccess) *modelAccessView {
	if a == nil {
		return nil
	}
	return &modelAccessView{All: a.All, Models: nonNilStrings(a.Models)}
}
