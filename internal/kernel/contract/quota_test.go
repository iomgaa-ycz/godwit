package contract_test

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var (
	quotaT0 = time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)
	quotaT1 = quotaT0.Add(time.Minute)
)

func win(name string, used float64) contract.QuotaWindow {
	return contract.QuotaWindow{Name: name, Used: used}
}

func checkQuota(t *testing.T, what string, got []contract.QuotaWindow, gotAt time.Time, want []contract.QuotaWindow, wantAt time.Time) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: windows = %v, want %v", what, got, want)
	}
	if !gotAt.Equal(wantAt) {
		t.Errorf("%s: observed at %v, want %v", what, gotAt, wantAt)
	}
}

func TestApplyQuota(t *testing.T) {
	old := []contract.QuotaWindow{win("5h", 10), win("7d", 20)}

	got, at, err := contract.ApplyQuota(old, quotaT0, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("day", 50)}, ObservedAt: quotaT1, Complete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkQuota(t, "complete replaces all", got, at, []contract.QuotaWindow{win("day", 50)}, quotaT1)

	got, at, err = contract.ApplyQuota(old, quotaT0, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("7d", 70), win("month", 5)}, ObservedAt: quotaT1,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkQuota(t, "partial replaces by name", got, at,
		[]contract.QuotaWindow{win("5h", 10), win("7d", 70), win("month", 5)}, quotaT1)

	got, at, err = contract.ApplyQuota(old, quotaT1, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("5h", 99)}, ObservedAt: quotaT0, Complete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkQuota(t, "older is ignored", got, at, old, quotaT1)

	got, at, err = contract.ApplyQuota(old, quotaT1, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("5h", 99)}, ObservedAt: quotaT1,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkQuota(t, "equal time applies", got, at, []contract.QuotaWindow{win("5h", 99), win("7d", 20)}, quotaT1)

	got, at, err = contract.ApplyQuota(old, quotaT0, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("5h", 99)}, Complete: true,
	})
	if err == nil {
		t.Error("zero ObservedAt: no error")
	}
	checkQuota(t, "zero ObservedAt", got, at, old, quotaT0)

	if want := []contract.QuotaWindow{win("5h", 10), win("7d", 20)}; !slices.Equal(old, want) {
		t.Errorf("the input was changed to %v", old)
	}
}

func TestApplyQuotaTwoSignalsOfOneAttempt(t *testing.T) {
	older := contract.QuotaSignal{Windows: []contract.QuotaWindow{win("a", 1), win("b", 2)}, ObservedAt: quotaT0}
	newer := contract.QuotaSignal{Windows: []contract.QuotaWindow{win("b", 3)}, ObservedAt: quotaT1}
	var ws []contract.QuotaWindow
	var at time.Time
	for _, sig := range []contract.QuotaSignal{older, newer} {
		var err error
		if ws, at, err = contract.ApplyQuota(ws, at, sig); err != nil {
			t.Fatal(err)
		}
	}
	checkQuota(t, "two signals", ws, at, []contract.QuotaWindow{win("a", 1), win("b", 3)}, quotaT1)
}

func TestApplyQuotaDoesNotShareSignal(t *testing.T) {
	for _, complete := range []bool{true, false} {
		sig := contract.QuotaSignal{Windows: []contract.QuotaWindow{win("a", 1)}, ObservedAt: quotaT0, Complete: complete}
		got, _, err := contract.ApplyQuota(nil, time.Time{}, sig)
		if err != nil {
			t.Fatal(err)
		}
		sig.Windows[0].Used = 42
		if got[0].Used != 1 {
			t.Errorf("complete=%v: kept window changed with the signal", complete)
		}
	}
}

func TestValidateQuotaAccepts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sig  contract.QuotaSignal
	}{
		{"no windows", contract.QuotaSignal{ObservedAt: quotaT0}},
		{"one window", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 10)}}},
		{"used 0", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 0)}}},
		{"used 100", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 100)}}},
		{"used 150", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 150)}}},
		{"two windows, two names", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 1), win("7d", 2)}}},
		{"complete snapshot", contract.QuotaSignal{ObservedAt: quotaT0, Complete: true, Windows: []contract.QuotaWindow{win("5h", 1)}}},
		{"span 0 and a span", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{
			{Name: "a"}, {Name: "b", Span: 5 * time.Hour},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := contract.ValidateQuota(tc.sig); err != nil {
				t.Errorf("ValidateQuota = %v, want nil", err)
			}
		})
	}
}

func TestValidateQuotaRejects(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sig  contract.QuotaSignal
		want string
	}{
		{"no ObservedAt", contract.QuotaSignal{Windows: []contract.QuotaWindow{win("5h", 1)}}, "ObservedAt"},
		{"no ObservedAt, complete", contract.QuotaSignal{Complete: true}, "ObservedAt"},
		{"empty name", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("", 1)}}, "no name"},
		{"empty name after a good one", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 1), win("", 1)}}, "no name"},
		{"same name twice", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 1), win("7d", 2), win("5h", 3)}}, "twice"},
		{"same name twice, complete", contract.QuotaSignal{ObservedAt: quotaT0, Complete: true, Windows: []contract.QuotaWindow{win("5h", 1), win("5h", 1)}}, "twice"},
		{"used NaN", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", math.NaN())}}, "finite"},
		{"used +Inf", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", math.Inf(1))}}, "finite"},
		{"used -Inf", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", math.Inf(-1))}}, "finite"},
		{"used -1", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", -1)}}, "below 0"},
		{"span -1ns", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{{Name: "5h", Span: -1}}}, "span"},
		{"span -5h", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{{Name: "5h", Used: 1, Span: -5 * time.Hour}}}, "span"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := contract.ValidateQuota(tc.sig)
			if err == nil {
				t.Fatalf("ValidateQuota accepted %+v", tc.sig)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
		})
	}
}

func TestApplyQuotaRefusesAnInvalidSignalWhole(t *testing.T) {
	t.Parallel()
	old := []contract.QuotaWindow{win("5h", 10), win("7d", 20)}
	for _, tc := range []struct {
		name string
		sig  contract.QuotaSignal
		want string
	}{
		{"no name, partial", contract.QuotaSignal{ObservedAt: quotaT1, Windows: []contract.QuotaWindow{win("5h", 50), win("", 1)}}, "no name"},
		{"same name twice, partial", contract.QuotaSignal{ObservedAt: quotaT1, Windows: []contract.QuotaWindow{win("5h", 50), win("5h", 60)}}, "twice"},
		{"same name twice, complete", contract.QuotaSignal{ObservedAt: quotaT1, Complete: true, Windows: []contract.QuotaWindow{win("5h", 50), win("5h", 60)}}, "twice"},
		{"NaN after a good window, partial", contract.QuotaSignal{ObservedAt: quotaT1, Windows: []contract.QuotaWindow{win("5h", 50), win("7d", math.NaN())}}, "finite"},
		{"NaN, complete", contract.QuotaSignal{ObservedAt: quotaT1, Complete: true, Windows: []contract.QuotaWindow{win("day", math.NaN())}}, "finite"},
		{"used -1", contract.QuotaSignal{ObservedAt: quotaT1, Windows: []contract.QuotaWindow{win("5h", -1)}}, "below 0"},
		{"span -1s", contract.QuotaSignal{ObservedAt: quotaT1, Windows: []contract.QuotaWindow{{Name: "5h", Used: 50, Span: -time.Second}}}, "span"},
		{"no ObservedAt", contract.QuotaSignal{Windows: []contract.QuotaWindow{win("5h", 50)}}, "ObservedAt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, at, err := contract.ApplyQuota(old, quotaT0, tc.sig)
			if err == nil {
				t.Fatal("ApplyQuota gave no error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
			checkQuota(t, "after an invalid signal", got, at, old, quotaT0)
		})
	}
	if want := []contract.QuotaWindow{win("5h", 10), win("7d", 20)}; !slices.Equal(old, want) {
		t.Errorf("the input was changed to %v", old)
	}
}

func TestApplyQuotaValidatesBeforeComparingTimes(t *testing.T) {
	t.Parallel()
	old := []contract.QuotaWindow{win("5h", 10)}
	for _, tc := range []struct {
		name string
		sig  contract.QuotaSignal
		want string
	}{
		{"older, NaN", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", math.NaN())}}, "finite"},
		{"older, no name", contract.QuotaSignal{ObservedAt: quotaT0, Complete: true, Windows: []contract.QuotaWindow{win("", 1)}}, "no name"},
		{"older, used -1", contract.QuotaSignal{ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", -1)}}, "below 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, at, err := contract.ApplyQuota(old, quotaT1, tc.sig)
			if err == nil {
				t.Fatal("ApplyQuota gave no error for an older, invalid signal")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not say %q", err, tc.want)
			}
			checkQuota(t, "older and invalid", got, at, old, quotaT1)
		})
	}

	got, at, err := contract.ApplyQuota(old, quotaT1, contract.QuotaSignal{
		ObservedAt: quotaT0, Windows: []contract.QuotaWindow{win("5h", 99)},
	})
	if err != nil {
		t.Fatalf("an older, valid signal gave %v", err)
	}
	checkQuota(t, "older and valid", got, at, old, quotaT1)
}

func TestApplyQuotaAppliesAnOverspentWindow(t *testing.T) {
	t.Parallel()
	old := []contract.QuotaWindow{win("5h", 10), win("7d", 20)}
	got, at, err := contract.ApplyQuota(old, quotaT0, contract.QuotaSignal{
		Windows: []contract.QuotaWindow{win("5h", 150)}, ObservedAt: quotaT1,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkQuota(t, "overspent", got, at, []contract.QuotaWindow{win("5h", 150), win("7d", 20)}, quotaT1)
}

func TestValidateQuotaTimeRange(t *testing.T) {
	t.Parallel()
	for _, tc := range timeRangeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := json.Marshal(tc.t.UTC()); (err == nil) != tc.ok {
				t.Fatalf("encoding/json error %v for %v, the test expects it to write it: %v", err, tc.t.UTC(), tc.ok)
			}
			for what, sig := range map[string]contract.QuotaSignal{
				"observed at": {ObservedAt: tc.t},
				"reset at":    {ObservedAt: quotaT0, Windows: []contract.QuotaWindow{{Name: "5h", Used: 1, Resets: tc.t}}},
			} {
				err := contract.ValidateQuota(sig)
				switch {
				case tc.ok && err != nil:
					t.Errorf("%s: ValidateQuota = %v, want nil", what, err)
				case !tc.ok && err == nil:
					t.Errorf("%s: ValidateQuota accepted a time encoding/json cannot write", what)
				case !tc.ok && !strings.Contains(err.Error(), "year"):
					t.Errorf("error %q does not say it is the year", err)
				}
			}
		})
	}
}
