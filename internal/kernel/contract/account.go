package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const redacted = "[credential redacted]"

var errCredentialSerialized = errors.New("a credential cannot be serialized: call Reveal at the point of use instead")

type Credential struct {
	secret *credentialBytes
}

type credentialBytes struct{ b []byte }

func NewCredential(b []byte) Credential {
	return Credential{secret: &credentialBytes{b: append([]byte(nil), b...)}}
}

func (c Credential) Reveal() []byte {
	if c.secret == nil {
		return nil
	}
	return append([]byte(nil), c.secret.b...)
}

func (c Credential) IsZero() bool { return c.secret == nil || len(c.secret.b) == 0 }

func (Credential) String() string { return redacted }

func (Credential) GoString() string { return redacted }

func (Credential) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck,gosec
}

func (Credential) LogValue() slog.Value { return slog.StringValue(redacted) }

func (Credential) MarshalJSON() ([]byte, error) { return nil, errCredentialSerialized }

func (Credential) MarshalText() ([]byte, error) { return nil, errCredentialSerialized }

var (
	_ fmt.Formatter                              = Credential{}
	_ fmt.Stringer                               = Credential{}
	_ fmt.GoStringer                             = Credential{}
	_ slog.LogValuer                             = Credential{}
	_ json.Marshaler                             = Credential{}
	_ interface{ MarshalText() ([]byte, error) } = Credential{}
)

type QuotaWindow struct {
	Name string

	Used float64

	Resets time.Time

	Span time.Duration
}

type QuotaBalance struct {
	Currency string
	Total    string
	Granted  string
	ToppedUp string
}

var quotaDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

type QuotaSignal struct {
	Windows []QuotaWindow

	Balances []QuotaBalance

	ObservedAt time.Time

	Complete bool
}

func ValidateQuota(sig QuotaSignal) error {
	if sig.ObservedAt.IsZero() {
		return errQuotaNotObserved
	}
	if err := checkYear("ObservedAt", sig.ObservedAt); err != nil {
		return err
	}
	seen := make(map[string]bool, len(sig.Windows))
	for i, w := range sig.Windows {
		switch {
		case w.Name == "":
			return fmt.Errorf("quota window %d has no name", i)
		case seen[w.Name]:
			return fmt.Errorf("quota window %q appears twice in one signal", w.Name)
		case math.IsNaN(w.Used) || math.IsInf(w.Used, 0):
			return fmt.Errorf("quota window %q: used is %v, not a finite number", w.Name, w.Used)
		case w.Used < 0:
			return fmt.Errorf("quota window %q: used is %v, below 0", w.Name, w.Used)
		case w.Span < 0:
			return fmt.Errorf("quota window %q: span is %v, below 0", w.Name, w.Span)
		}
		if err := checkYear(fmt.Sprintf("the Resets of quota window %q", w.Name), w.Resets); err != nil {
			return err
		}
		seen[w.Name] = true
	}
	for i, b := range sig.Balances {
		if strings.TrimSpace(b.Currency) == "" {
			return fmt.Errorf("quota balance %d has no currency", i)
		}
		for _, amount := range []string{b.Total, b.Granted, b.ToppedUp} {
			if !quotaDecimal.MatchString(amount) {
				return fmt.Errorf("quota balance %d has an invalid decimal amount", i)
			}
		}
	}
	return nil
}

var errQuotaNotObserved = errors.New("quota signal has no ObservedAt")

func checkYear(what string, t time.Time) error {
	if y := t.UTC().Year(); y < 0 || y > 9999 {
		return fmt.Errorf("%s is in the year %d (UTC), outside 0 to 9999: it cannot be written to the state file", what, y)
	}
	return nil
}

func ApplyQuota(windows []QuotaWindow, observedAt time.Time, sig QuotaSignal) ([]QuotaWindow, time.Time, error) {
	if err := ValidateQuota(sig); err != nil {
		return windows, observedAt, fmt.Errorf("%w; not applied", err)
	}
	if sig.ObservedAt.Before(observedAt) {
		return windows, observedAt, nil
	}
	if sig.Complete {
		return slices.Clone(sig.Windows), sig.ObservedAt, nil
	}
	out := slices.Clone(windows)
	for _, w := range sig.Windows {
		if i := slices.IndexFunc(out, func(o QuotaWindow) bool { return o.Name == w.Name }); i >= 0 {
			out[i] = w
			continue
		}
		out = append(out, w)
	}
	return out, sig.ObservedAt, nil
}

type UpstreamAccount struct {
	ID string

	Adapter string

	Credential Credential

	Settings any

	Proxy string
}

type Candidate struct {
	Model     string
	AccountID string
	Weight    int
	Quota     []QuotaWindow

	Cooling bool
}

type CredentialVersion string

type CooldownRecord struct {
	AccountID string

	Model string

	UpstreamModel string

	Until time.Time

	UntilCredentialChange bool

	CredentialVersion CredentialVersion

	RateLimit bool
	RateCount int

	AuthFailure bool
}

type QuotaRecord struct {
	AccountID  string
	Windows    []QuotaWindow
	Balances   []QuotaBalance
	ObservedAt time.Time
}

type AffinityRecord struct {
	Session   string
	AccountID string
	Model     string
	Turn      int

	CacheRead  int64
	CacheWrite int64
	At         time.Time
}

type State struct {
	Cooldowns  []CooldownRecord
	Quotas     []QuotaRecord
	Affinities []AffinityRecord
}
