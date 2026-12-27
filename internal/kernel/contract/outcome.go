package contract

import (
	"fmt"
	"net/http"
	"time"
)

type OutcomeKind string

const (
	OutcomeSuccess OutcomeKind = "success"

	OutcomeRequestRejected OutcomeKind = "request_rejected"

	OutcomeRefused OutcomeKind = "refused"

	OutcomeResultInvalid OutcomeKind = "result_invalid"

	OutcomeExhausted OutcomeKind = "exhausted"

	OutcomeDeadline OutcomeKind = "deadline_exceeded"

	OutcomeStalled OutcomeKind = "stalled"

	OutcomeInternal OutcomeKind = "internal_error"

	OutcomeCanceled OutcomeKind = "canceled"
)

const statusClientClosedRequest = 499

type ExhaustedReason string

const (
	ReasonRetryExhausted ExhaustedReason = "retry_exhausted"

	ReasonNoSources ExhaustedReason = "no_sources"
)

type Outcome struct {
	Kind OutcomeKind

	Status int

	Message string

	Reason ExhaustedReason

	RetryAfter time.Duration

	Raw      []byte
	Protocol string
	Type     string
	Code     string
	Param    string
}

func (o Outcome) StatusCode() int {
	switch o.Kind {
	case OutcomeSuccess:
		return http.StatusOK
	case OutcomeRefused:
		if !errorStatus(o.Status) {
			return http.StatusForbidden
		}
		return o.Status
	case OutcomeRequestRejected:
		if o.Status == 0 {
			return http.StatusBadRequest
		}
		return o.Status
	case OutcomeCanceled:
		return statusClientClosedRequest
	case OutcomeResultInvalid:
		return http.StatusUnprocessableEntity
	case OutcomeExhausted, OutcomeStalled:
		return http.StatusServiceUnavailable
	case OutcomeDeadline:
		return http.StatusGatewayTimeout
	}

	return http.StatusInternalServerError
}

type Reject struct {
	Status  int
	Message string

	Type string
	Code string

	Err error
}

func (r *Reject) Error() string {
	s := fmt.Sprintf("refused (status %d): %s", r.Status, r.Message)
	if r.Err != nil {
		s += ": " + r.Err.Error()
	}
	return s
}

func (r *Reject) Unwrap() error { return r.Err }

func (r *Reject) Validate() error {
	if r.Status != 0 && !errorStatus(r.Status) {
		return fmt.Errorf("refusal with status %d: it must be 400 to 599", r.Status)
	}
	return nil
}

func (r *Reject) Outcome() Outcome {
	return Outcome{Kind: OutcomeRefused, Status: r.Status, Message: r.Message, Type: r.Type, Code: r.Code}
}
