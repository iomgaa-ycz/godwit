package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var at = time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)

func TestFailureSurvivesTwoWraps(t *testing.T) {
	t.Parallel()
	inner := io.ErrUnexpectedEOF
	f := &contract.Failure{
		Category:   contract.Transient,
		Pushback:   true,
		RetryAfter: 7 * time.Second,
		Status:     429,
		Message:    "slow down",
		Err:        inner,
	}
	err := fmt.Errorf("outer: %w", fmt.Errorf("middle: %w", f))

	var got *contract.Failure
	if !errors.As(err, &got) {
		t.Fatalf("errors.As found no *Failure in %v", err)
	}
	if got.Category != contract.Transient || !got.Pushback || got.RetryAfter != 7*time.Second ||
		got.Status != 429 || got.Message != "slow down" {
		t.Errorf("fields changed through wrapping: %+v", got)
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Error("the failure's underlying error is not reachable with errors.Is")
	}
}

func TestInternalErrorSurvivesTwoWraps(t *testing.T) {
	t.Parallel()
	ie := &contract.InternalError{Message: "plugin panicked"}
	err := fmt.Errorf("outer: %w", fmt.Errorf("middle: %w", ie))
	var got *contract.InternalError
	if !errors.As(err, &got) || got.Message != "plugin panicked" {
		t.Fatalf("errors.As(%v) = %v, %+v", err, errors.As(err, &got), got)
	}
	var f *contract.Failure
	if errors.As(err, &f) {
		t.Error("an internal error reads as a failure")
	}
}

func TestFailureValidateRejects(t *testing.T) {
	t.Parallel()
	soon := at.Add(time.Minute)
	for _, tc := range []struct {
		name string
		f    contract.Failure
	}{
		{"refused on Transient", contract.Failure{Category: contract.Transient, Refused: true}},
		{"refused on SourceDead", contract.Failure{Category: contract.SourceDead, Refused: true}},
		{"refused on RequestRejected", contract.Failure{Category: contract.RequestRejected, Refused: true}},
		{"refused with cooldown", contract.Failure{
			Category: contract.ResultInvalid, Refused: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: soon},
		}},
		{"pushback on SourceDead", contract.Failure{Category: contract.SourceDead, Pushback: true}},
		{"pushback on RequestRejected", contract.Failure{Category: contract.RequestRejected, Pushback: true}},
		{"pushback on ResultInvalid", contract.Failure{Category: contract.ResultInvalid, Pushback: true}},
		{"skip adapter without pushback", contract.Failure{Category: contract.Transient, SkipAdapter: true}},
		{"skip adapter on SourceDead", contract.Failure{Category: contract.SourceDead, SkipAdapter: true}},
		{"skip adapter with cooldown", contract.Failure{
			Category: contract.Transient, Pushback: true, SkipAdapter: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: soon},
		}},
		{"model scope without model", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Until: soon},
		}},
		{"until credential change with an end time", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange, Until: soon},
		}},
		{"account scope without an end time", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount},
		}},
		{"model scope without an end time", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m"},
		}},
		{"unknown category", contract.Failure{Category: "flaky"}},
		{"empty category", contract.Failure{}},
		{"unknown scope", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: "forever", Until: soon},
		}},
		{"negative retry-after", contract.Failure{Category: contract.Transient, RetryAfter: -time.Second}},

		{"request rejected with 200", contract.Failure{Category: contract.RequestRejected, Status: 200}},
		{"request rejected with 302", contract.Failure{Category: contract.RequestRejected, Status: 302}},
		{"request rejected with 600", contract.Failure{Category: contract.RequestRejected, Status: 600}},

		{"empty reply on SourceDead", contract.Failure{Category: contract.SourceDead, EmptyReply: true}},
		{"empty reply on RequestRejected", contract.Failure{Category: contract.RequestRejected, EmptyReply: true}},
		{"empty reply on ResultInvalid", contract.Failure{Category: contract.ResultInvalid, EmptyReply: true}},
		{"empty reply with pushback", contract.Failure{Category: contract.Transient, EmptyReply: true, Pushback: true}},
		{"empty reply with pushback and skip adapter", contract.Failure{
			Category: contract.Transient, EmptyReply: true, Pushback: true, SkipAdapter: true,
		}},

		{"unreached on SourceDead", contract.Failure{Category: contract.SourceDead, Unreached: true}},
		{"unreached on RequestRejected", contract.Failure{Category: contract.RequestRejected, Unreached: true}},
		{"unreached on ResultInvalid", contract.Failure{Category: contract.ResultInvalid, Unreached: true}},
		{"unreached with pushback", contract.Failure{Category: contract.Transient, Unreached: true, Pushback: true}},

		{"unreached with skip adapter", contract.Failure{Category: contract.Transient, Unreached: true, SkipAdapter: true}},
		{"unreached with pushback and skip adapter", contract.Failure{
			Category: contract.Transient, Unreached: true, Pushback: true, SkipAdapter: true,
		}},

		{"unreached with empty reply", contract.Failure{Category: contract.Transient, Unreached: true, EmptyReply: true}},
		{"unreached with an account cooldown", contract.Failure{
			Category: contract.Transient, Unreached: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: soon},
		}},
		{"unreached with a model cooldown", contract.Failure{
			Category: contract.Transient, Unreached: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: soon},
		}},

		{"unreached with a quota signal", contract.Failure{
			Category: contract.Transient, Unreached: true,
			Quota: &contract.QuotaSignal{ObservedAt: at, Windows: []contract.QuotaWindow{{Name: "5h", Used: 99}}},
		}},

		{"raw without a protocol", contract.Failure{
			Category: contract.RequestRejected, Status: 400, Raw: []byte(`{"error":"x"}`),
		}},
		{"raw without a protocol on a transient failure", contract.Failure{
			Category: contract.Transient, Status: 500, Raw: []byte("oops"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.f.Validate(); err == nil {
				t.Errorf("Validate accepted %+v", tc.f)
			}
		})
	}
}

func TestFailureValidateNewRulesSayWhich(t *testing.T) {
	t.Parallel()
	soon := at.Add(time.Minute)
	for _, tc := range []struct {
		name string
		f    contract.Failure
		want string
	}{
		{"unreached on SourceDead", contract.Failure{Category: contract.SourceDead, Unreached: true}, "unreached"},
		{"unreached on RequestRejected", contract.Failure{Category: contract.RequestRejected, Unreached: true}, "unreached"},
		{"unreached with pushback", contract.Failure{Category: contract.Transient, Unreached: true, Pushback: true}, "unreached"},

		{"unreached with pushback and skip adapter", contract.Failure{
			Category: contract.Transient, Unreached: true, Pushback: true, SkipAdapter: true,
		}, "unreached with pushback"},

		{"unreached with skip adapter and no pushback", contract.Failure{
			Category: contract.Transient, Unreached: true, SkipAdapter: true,
		}, "skip-adapter"},
		{"unreached with empty reply", contract.Failure{
			Category: contract.Transient, Unreached: true, EmptyReply: true,
		}, "unreached with empty reply"},
		{"unreached with a cooldown", contract.Failure{
			Category: contract.Transient, Unreached: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: soon},
		}, "unreached"},
		{"unreached with a quota signal", contract.Failure{
			Category: contract.Transient, Unreached: true,
			Quota: &contract.QuotaSignal{ObservedAt: at},
		}, "unreached with quota signal"},
		{"raw without a protocol", contract.Failure{
			Category: contract.RequestRejected, Raw: []byte(`{"error":"x"}`),
		}, "Protocol"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.f.Validate()
			if err == nil {
				t.Fatalf("Validate accepted %+v", tc.f)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
		})
	}
}

func TestFailureValidateAccepts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		f    contract.Failure
	}{
		{"transient with pushback and retry-after", contract.Failure{
			Category: contract.Transient, Pushback: true, RetryAfter: 30 * time.Second, Status: 429,
		}},
		{"source dead with a model cooldown", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: at.Add(12 * time.Hour)},
		}},
		{"transient with pushback and skip adapter", contract.Failure{
			Category: contract.Transient, Pushback: true, SkipAdapter: true,
		}},

		{"source dead cooling until the past", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: at.Add(-5 * time.Second)},
		}},
		{"until credential change", contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
		}},
		{"refused result", contract.Failure{Category: contract.ResultInvalid, Refused: true}},
		{"plain request rejected", contract.Failure{Category: contract.RequestRejected, Status: 400}},
		{"request rejected with 599", contract.Failure{Category: contract.RequestRejected, Status: 599}},
		{"request rejected with no status", contract.Failure{Category: contract.RequestRejected}},

		{"transient with 200", contract.Failure{Category: contract.Transient, Status: 200}},
		{"plain result invalid", contract.Failure{Category: contract.ResultInvalid}},
		{"empty reply on a transient failure", contract.Failure{Category: contract.Transient, EmptyReply: true, Message: "the reply says nothing"}},
		{"unreached alone", contract.Failure{Category: contract.Transient, Unreached: true}},
		{"unreached with a message, a retry-after and a status", contract.Failure{
			Category: contract.Transient, Unreached: true, Message: "the proxy refused the connection",
			RetryAfter: 3 * time.Second, Status: 502,
		}},

		{"raw with a protocol", contract.Failure{
			Category: contract.RequestRejected, Status: 400, Raw: []byte(`{"error":"x"}`), Protocol: "some-protocol",
			Type: "invalid_request", Code: "bad_param", Param: "model",
			Header: http.Header{"X-Request-Id": {"r1"}},
		}},
		{"a protocol without a body", contract.Failure{Category: contract.Transient, Protocol: "some-protocol"}},
		{"an empty body without a protocol", contract.Failure{Category: contract.RequestRejected, Raw: []byte{}}},
		{"type, code and param without a body", contract.Failure{
			Category: contract.ResultInvalid, Type: "t", Code: "c", Param: "p",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.f.Validate(); err != nil {
				t.Errorf("Validate(%+v) = %v", tc.f, err)
			}
		})
	}
}

func TestRejectValidate(t *testing.T) {
	t.Parallel()
	for _, status := range []int{0, 400, 401, 402, 403, 451, 599} {
		if err := (&contract.Reject{Status: status}).Validate(); err != nil {
			t.Errorf("Reject{Status: %d}.Validate() = %v", status, err)
		}
	}
	for _, status := range []int{200, 204, 302, 399, 600, -1} {
		if err := (&contract.Reject{Status: status}).Validate(); err == nil {
			t.Errorf("Reject{Status: %d}.Validate() accepted it", status)
		}
	}
}

func TestStoppedSurvivesWrapsAndUnwrapsToContext(t *testing.T) {
	t.Parallel()
	stop := &contract.Stopped{Reason: contract.StopDeadline, Err: context.DeadlineExceeded}
	err := fmt.Errorf("re-ask: %w", fmt.Errorf("sub-attempt: %w", stop))
	var got *contract.Stopped
	if !errors.As(err, &got) || got.Reason != contract.StopDeadline {
		t.Fatalf("errors.As(%v) found %+v", err, got)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("the context error is not reachable with errors.Is")
	}
	if want := "re-ask: sub-attempt: stopped by the kernel (deadline): context deadline exceeded"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
	var f *contract.Failure
	var ie *contract.InternalError
	if errors.As(err, &f) || errors.As(err, &ie) {
		t.Error("a stop reads as a failure or an internal error")
	}
}

var timeRangeCases = []struct {
	name string
	t    time.Time
	ok   bool
}{
	{"year 10000", time.Date(10000, time.June, 1, 12, 0, 0, 0, time.UTC), false},
	{"year -1", time.Date(-1, time.June, 1, 12, 0, 0, 0, time.UTC), false},
	{"year 9999", time.Date(9999, time.June, 1, 12, 0, 0, 0, time.UTC), true},
	{"year 0", time.Date(0, time.June, 1, 12, 0, 0, 0, time.UTC), true},
	{"9999 in the zone, 10000 in UTC", time.Date(9999, time.December, 31, 23, 0, 0, 0, time.FixedZone("west", -5*3600)), false},
	{"0 in the zone, -1 in UTC", time.Date(0, time.January, 1, 1, 0, 0, 0, time.FixedZone("east", 2*3600)), false},
	{"10000 in the zone, 9999 in UTC", time.Date(10000, time.January, 1, 2, 0, 0, 0, time.FixedZone("east", 5*3600)), true},
	{"-1 in the zone, 0 in UTC", time.Date(-1, time.December, 31, 22, 0, 0, 0, time.FixedZone("west", -5*3600)), true},
}

func TestFailureValidateCooldownTimeRange(t *testing.T) {
	t.Parallel()
	for _, tc := range timeRangeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := json.Marshal(tc.t.UTC()); (err == nil) != tc.ok {
				t.Fatalf("encoding/json error %v for %v, the test expects it to write it: %v", err, tc.t.UTC(), tc.ok)
			}
			for _, f := range []contract.Failure{
				{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: tc.t}},
				{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: tc.t}},
			} {
				err := f.Validate()
				switch {
				case tc.ok && err != nil:
					t.Errorf("%s cooldown: Validate = %v, want nil", f.Cooldown.Scope, err)
				case !tc.ok && err == nil:
					t.Errorf("%s cooldown: Validate accepted a time encoding/json cannot write", f.Cooldown.Scope)
				case !tc.ok && !strings.Contains(err.Error(), "year"):
					t.Errorf("error %q does not say it is the year", err)
				}
			}
		})
	}
}
