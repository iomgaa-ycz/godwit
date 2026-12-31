package godwit

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type kind struct {
	text   string
	parent error
}

func (k *kind) Error() string {
	return "godwit: " + k.text
}

func (k *kind) Unwrap() error {
	return k.parent
}

// The kinds of [*Error], for use with [errors.Is].
//
// [ErrModelNotFound], [ErrProjectFull] and [ErrBudgetExceeded] also match
// [ErrRequestRejected]. An error with an outcome this version does not know matches
// none of them.
var (
	// ErrGatewayUnavailable means the gateway had no source left for the call, or
	// gave up after its own retries. Error.Reason and Error.RetryAfter say more.
	ErrGatewayUnavailable error = &kind{text: "gateway unavailable"}

	// ErrCallDeadlineExceeded means the deadline of the call passed at the gateway.
	ErrCallDeadlineExceeded error = &kind{text: "call deadline exceeded"}

	// ErrResultInvalid means the gateway got no valid result from the upstreams.
	ErrResultInvalid error = &kind{text: "result invalid"}

	// ErrGatewayInternal means the gateway itself failed.
	ErrGatewayInternal error = &kind{text: "internal gateway error"}

	// ErrAuthentication means the API key was refused.
	ErrAuthentication error = &kind{text: "authentication failed"}

	// ErrPermissionDenied means the API key may not make this call.
	ErrPermissionDenied error = &kind{text: "permission denied"}

	// ErrRequestRejected means the request itself was refused.
	ErrRequestRejected error = &kind{text: "request rejected"}

	// ErrModelNotFound means the gateway serves no model of this name.
	ErrModelNotFound error = &kind{text: "model not found", parent: ErrRequestRejected}

	// ErrProjectFull means the project has no free place. Error.RetryAfter may say
	// when to try again.
	ErrProjectFull error = &kind{text: "project full", parent: ErrRequestRejected}

	// ErrBudgetExceeded means a team budget the call counts in has reached its cap.
	// Error.RetryAfter may say when the budget starts again.
	ErrBudgetExceeded error = &kind{text: "budget exceeded", parent: ErrRequestRejected}

	// ErrAdmin means the management interface answered with an error. Error.Code
	// holds the reason code, one of [AdminReasonCodes] or a newer one.
	ErrAdmin error = &kind{text: "management request failed"}

	// ErrTransport means no complete answer arrived. A write may have taken effect,
	// and a model call may have been billed. If the caller's context ended the call,
	// the error also matches [context.Canceled] or [context.DeadlineExceeded].
	ErrTransport error = &kind{text: "no complete answer from the gateway"}

	// ErrResponseFormat means a success answer was not JSON or lacked a required
	// field.
	ErrResponseFormat error = &kind{text: "unexpected answer format"}
)

// AdminReasonCodes lists the reason codes the management interface declares, in
// ascending order. A newer gateway may send others in Error.Code.
var AdminReasonCodes = []string{
	"account_changed",
	"account_exists",
	"account_not_found",
	"account_refused",
	"account_write_failed",
	"adapter_unavailable",
	"admin_uninitialized",
	"bad_request",
	"banned",
	"budgets_unavailable",
	"call_not_found",
	"config_read_only",
	"cross_origin",
	"discovery_in_progress",
	"discovery_unavailable",
	"discovery_unsupported",
	"event_not_found",
	"forbidden",
	"generation_changed",
	"insecure_transport",
	"internal_error",
	"invalid_account",
	"last_admin_protected",
	"ledger_failed",
	"ledger_not_ready",
	"ledger_unavailable",
	"login_in_progress",
	"login_session_not_found",
	"login_sessions_full",
	"login_upstream_failed",
	"method_not_allowed",
	"name_conflict",
	"not_found",
	"password_change_required",
	"pricing_unavailable",
	"reload_timeout",
	"reload_unavailable",
	"remote_disabled",
	"restore_in_progress",
	"restore_unavailable",
	"restore_unsupported",
	"template_account",
	"unauthorized",
	"unknown_preset",
}

// Error describes a call that failed after it was sent. Its kind is one of the Err
// variables, for use with [errors.Is].
//
// StatusCode is 0 and the other answer fields are empty when no complete answer
// arrived. Outcome is the X-Godwit-Outcome header. Code is the reason code: for a
// model call only a code the gateway defines, never an upstream's own code.
// BodyText is the answer body, at most 2048 characters with the middle cut out.
//
// Reason, only for [ErrGatewayUnavailable], is the reason code or else the outcome.
// RetryAfter, only for [ErrGatewayUnavailable], [ErrProjectFull] and
// [ErrBudgetExceeded], is the Retry-After header in seconds; nil means missing or
// invalid, which differs from 0.
//
// Attempts is the number of attempts the client started.
//
// The client's own keys, and the credential and proxy of an account in the request,
// are replaced by [REDACTED] in every field.
type Error struct {
	StatusCode int
	Outcome    string
	Code       string
	CallID     string
	BodyText   string
	Reason     string
	RetryAfter *float64
	Attempts   int

	kind   error
	cause  error
	detail string
}

// Error returns the kind of the failure with the status and reason code, or with
// the transport fault. It never holds a key of the client.
func (e *Error) Error() string {
	text := "godwit: call failed"
	if e.kind != nil {
		text = e.kind.Error()
	}
	var notes []string
	if e.StatusCode != 0 {
		notes = append(notes, "HTTP "+strconv.Itoa(e.StatusCode))
	}
	if e.Code != "" {
		notes = append(notes, e.Code)
	}
	if len(notes) > 0 {
		text += " (" + strings.Join(notes, ", ") + ")"
	}
	if e.detail != "" {
		text += ": " + e.detail
	}
	return text
}

// Unwrap returns the kind of the error and, when the caller's context ended the
// call, the error of that context.
func (e *Error) Unwrap() []error {
	return slices.DeleteFunc([]error{e.kind, e.cause}, func(err error) bool { return err == nil })
}

var (
	reasonOutcomes = map[string]string{
		"no_sources":        "exhausted",
		"retry_exhausted":   "exhausted",
		"stalled":           "stalled",
		"deadline_exceeded": "deadline_exceeded",
		"result_invalid":    "result_invalid",
		"internal_error":    "internal_error",
	}
	outcomeKinds = map[string]error{
		"exhausted":         ErrGatewayUnavailable,
		"stalled":           ErrGatewayUnavailable,
		"deadline_exceeded": ErrCallDeadlineExceeded,
		"result_invalid":    ErrResultInvalid,
		"internal_error":    ErrGatewayInternal,
	}
	refusals = map[string]struct {
		status int
		kind   error
	}{
		"model_not_found":       {http.StatusNotFound, ErrModelNotFound},
		"project_full":          {http.StatusTooManyRequests, ErrProjectFull},
		"project_required":      {http.StatusBadRequest, ErrRequestRejected},
		"model_not_allowed":     {http.StatusForbidden, ErrPermissionDenied},
		"budget_exceeded":       {http.StatusTooManyRequests, ErrBudgetExceeded},
		"model_unpriced":        {http.StatusForbidden, ErrPermissionDenied},
		"budget_log_unwritable": {http.StatusServiceUnavailable, ErrGatewayUnavailable},
	}
)

func answerError(kind error, got *answer, redact *redactor, code string) *Error {
	return &Error{
		StatusCode: got.status,
		Outcome:    redact.text(got.header.Get("X-Godwit-Outcome")),
		Code:       redact.text(code),
		CallID:     redact.text(got.header.Get("X-Godwit-Call-Id")),
		BodyText:   shorten(redact.body(got.body)),
		kind:       kind,
	}
}

func adminError(got *answer, redact *redactor) *Error {
	code, message := errorCode(got.body, "error")
	if !message {
		code = ""
	}
	return answerError(ErrAdmin, got, redact, code)
}

func modelError(got *answer, redact *redactor) *Error {
	outcome := got.header.Get("X-Godwit-Outcome")
	found, _ := errorCode(got.body, "error", "detail")
	code, kind := "", error(nil)
	if reasonOutcomes[found] != "" {
		code = found
	}
	refusal, refused := refusals[found]
	switch {
	case refused && (outcome == "" || outcome == "refused") && refusal.status == got.status:
		code, kind = found, refusal.kind
	case outcome != "":
		kind = outcomeKinds[outcome]
		if outcome == "refused" || outcome == "request_rejected" {
			kind = rejection(got.status)
		}
	case code != "":
		kind = outcomeKinds[reasonOutcomes[code]]
	case got.status == http.StatusServiceUnavailable:
		kind = ErrGatewayUnavailable
	case got.status >= http.StatusInternalServerError:
		kind = ErrGatewayInternal
	default:
		kind = rejection(got.status)
	}
	failure := answerError(kind, got, redact, code)
	if errors.Is(kind, ErrGatewayUnavailable) {
		failure.Reason = failure.Code
		if failure.Reason == "" {
			failure.Reason = failure.Outcome
		}
	}
	if errors.Is(kind, ErrGatewayUnavailable) || errors.Is(kind, ErrProjectFull) || errors.Is(kind, ErrBudgetExceeded) {
		failure.RetryAfter = retryAfter(got.header.Get("Retry-After"))
	}
	return failure
}

func rejection(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return ErrAuthentication
	case http.StatusForbidden:
		return ErrPermissionDenied
	}
	return ErrRequestRejected
}

func errorCode(body []byte, fields ...string) (string, bool) {
	var whole map[string]json.RawMessage
	if json.Unmarshal(body, &whole) != nil {
		return "", false
	}
	for _, field := range fields {
		var detail map[string]any
		if json.Unmarshal(whole[field], &detail) != nil {
			continue
		}
		if code, ok := detail["code"].(string); ok {
			_, message := detail["message"].(string)
			return code, message
		}
	}
	return "", false
}

func retryAfter(value string) *float64 {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil {
		when, err := http.ParseTime(value)
		if err != nil {
			return nil
		}
		seconds = max(0, time.Until(when).Seconds())
	}
	if !(seconds >= 0 && seconds <= math.MaxFloat64) {
		return nil
	}
	return &seconds
}

func argumentError(format string, values ...any) error {
	return fmt.Errorf("godwit: "+format, values...)
}
