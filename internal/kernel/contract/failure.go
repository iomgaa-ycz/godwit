package contract

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type Category string

const (
	Transient Category = "transient"

	SourceDead Category = "source_dead"

	RequestRejected Category = "request_rejected"

	ResultInvalid Category = "result_invalid"
)

func (c Category) valid() bool {
	switch c {
	case Transient, SourceDead, RequestRejected, ResultInvalid:
		return true
	}
	return false
}

type CooldownScope string

const (
	CooldownAccount CooldownScope = "account"

	CooldownModel CooldownScope = "model"

	CooldownUntilCredentialChange CooldownScope = "until_credential_change" //nolint:gosec
)

type Cooldown struct {
	Scope CooldownScope

	Model string

	Until time.Time

	Reason string
}

type Failure struct {
	Category Category

	Pushback bool

	Refused bool

	Cooldown *Cooldown

	RetryAfter time.Duration

	SkipAdapter bool

	Quota *QuotaSignal

	Status int

	Message string

	Usage Usage

	EmptyReply bool

	Raw []byte

	Protocol string

	Type  string
	Code  string
	Param string

	Header http.Header

	Unreached bool

	Err error
}

func (f *Failure) Error() string {
	var b strings.Builder
	b.WriteString(string(f.Category))
	if f.Status != 0 {
		fmt.Fprintf(&b, " (status %d)", f.Status)
	}
	if f.Message != "" {
		b.WriteString(": ")
		b.WriteString(f.Message)
	}
	if f.Err != nil {
		b.WriteString(": ")
		b.WriteString(f.Err.Error())
	}
	return b.String()
}

func (f *Failure) Unwrap() error { return f.Err }

func (f *Failure) Validate() error {
	if !f.Category.valid() {
		return fmt.Errorf("failure category %q is not one of the four", f.Category)
	}
	if f.Category == RequestRejected && f.Status != 0 && !errorStatus(f.Status) {
		return fmt.Errorf("request rejected with status %d: the caller gets it, so it must be 400 to 599", f.Status)
	}
	if f.Pushback && f.Category != Transient {
		return fmt.Errorf("pushback on a %s failure: only a transient failure can push back", f.Category)
	}
	if f.Refused {
		if f.Category != ResultInvalid {
			return fmt.Errorf("refused on a %s failure: only a result-invalid failure can be refused", f.Category)
		}
		if f.Cooldown != nil {
			return errors.New("refused with cooldown advice: the account is not at fault")
		}
	}
	if f.SkipAdapter {
		if f.Category != Transient || !f.Pushback {
			return errors.New("skip-adapter needs a transient failure with pushback")
		}
		if f.Cooldown != nil {
			return errors.New("skip-adapter with cooldown advice: a skipped adapter cools no account")
		}
	}
	if f.EmptyReply {
		switch {
		case f.Category != Transient:
			return fmt.Errorf("empty reply on a %s failure: only a transient failure can be an empty reply", f.Category)
		case f.Pushback:
			return errors.New("empty reply with pushback: an upstream that said nothing is not pushing back")
		case f.SkipAdapter:

			return errors.New("empty reply with skip-adapter: an upstream that said nothing is not an adapter at capacity")
		}
	}
	if f.Unreached {
		switch {
		case f.Category != Transient:
			return fmt.Errorf("unreached on a %s failure: only a transient failure can be unreached", f.Category)
		case f.Pushback:
			return errors.New("unreached with pushback: a request that never arrived was not pushed back")
		case f.EmptyReply:
			return errors.New("unreached with empty reply: a request that never arrived got no reply, empty or not")
		case f.Cooldown != nil:
			return errors.New("unreached with cooldown advice: the account is not at fault")
		case f.Quota != nil:
			return errors.New("unreached with quota signal: a request that never arrived has no response to carry one")
		}
	}
	if len(f.Raw) > 0 && f.Protocol == "" {
		return errors.New("error body without a protocol: Protocol is required when Raw is not empty")
	}
	if f.RetryAfter < 0 {
		return fmt.Errorf("negative retry-after %v", f.RetryAfter)
	}
	if c := f.Cooldown; c != nil {
		switch c.Scope {
		case CooldownAccount, CooldownModel:
			if c.Until.IsZero() {
				return fmt.Errorf("%s cooldown without an end time", c.Scope)
			}
			if err := checkYear(string(c.Scope)+" cooldown's end time", c.Until); err != nil {
				return err
			}
			if c.Scope == CooldownModel && c.Model == "" {
				return errors.New("model cooldown without a model")
			}
			if c.Scope == CooldownAccount && c.Model != "" {
				return errors.New("account cooldown names a model: use the model scope")
			}
		case CooldownUntilCredentialChange:
			if !c.Until.IsZero() {
				return errors.New("until-credential-change cooldown with an end time: it ends when the credential changes")
			}
			if c.Model != "" {
				return errors.New("until-credential-change cooldown names a model: it covers the account")
			}
		default:
			return fmt.Errorf("cooldown scope %q is not one of the three", c.Scope)
		}
	}
	return nil
}

type InternalError struct {
	Message string
	Err     error
}

func (e *InternalError) Error() string {
	if e.Err == nil {
		return "internal error: " + e.Message
	}
	return "internal error: " + e.Message + ": " + e.Err.Error()
}

func (e *InternalError) Unwrap() error { return e.Err }

func errorStatus(status int) bool { return status >= 400 && status <= 599 }

type StopReason string

const (
	StopDeadline StopReason = "deadline"

	StopRetryBudget StopReason = "retry_budget"

	StopStalled StopReason = "stalled"

	StopCallerGone StopReason = "caller_gone"

	StopWatchdog StopReason = "watchdog"
)

type Stopped struct {
	Reason StopReason

	Err error
}

func (s *Stopped) Error() string {
	if s.Err == nil {
		return "stopped by the kernel (" + string(s.Reason) + ")"
	}
	return "stopped by the kernel (" + string(s.Reason) + "): " + s.Err.Error()
}

func (s *Stopped) Unwrap() error { return s.Err }
