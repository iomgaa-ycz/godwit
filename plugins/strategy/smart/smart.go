package smart

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "smart"

const (
	lowShare   = 90
	spentShare = 98
)

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"strategy"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	undo, err := ctx.Registry().Strategy(ID, strategy{})
	if err != nil {
		return fmt.Errorf("%s: register strategy: %w", ID, err)
	}
	ctx.OnDispose(undo)
	return nil
}

func checkConfig(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return fmt.Errorf("%s: takes no configuration (only null or {}): %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: configuration has data after its JSON value", ID)
	}
	return nil
}

type strategy struct{}

var _ contract.Strategy = strategy{}

type seat struct {
	used float64

	renews []time.Time
}

func (strategy) Order(_ context.Context, _ *contract.Call, cands []contract.Candidate) ([]int, error) {
	now := time.Now()
	seats := make([]seat, len(cands))
	var fine, low, spent []int
	for i, c := range cands {
		seats[i] = seatOf(c.Quota, now)
		switch {
		case seats[i].used >= spentShare:
			spent = append(spent, i)
		case seats[i].used >= lowShare:
			low = append(low, i)
		default:
			fine = append(fine, i)
		}
	}
	slices.SortStableFunc(fine, func(a, b int) int { return compareRenewals(seats[a].renews, seats[b].renews) })
	for _, group := range [][]int{low, spent} {
		slices.SortStableFunc(group, func(a, b int) int { return cmp.Compare(seats[a].used, seats[b].used) })
	}
	return slices.Concat(fine, low, spent), nil
}

func seatOf(windows []contract.QuotaWindow, now time.Time) seat {
	var s seat

	sorted := slices.Clone(windows)

	for i := range sorted {
		if !sorted[i].Resets.After(now) {
			sorted[i].Resets = time.Time{}
			if sorted[i].Span > 0 {
				sorted[i].Resets = now.Add(sorted[i].Span)
			}
		}
	}

	slices.SortStableFunc(sorted, func(a, b contract.QuotaWindow) int {
		if a.Span != b.Span {
			return cmp.Compare(b.Span, a.Span)
		}
		return b.Resets.Compare(a.Resets)
	})
	for _, w := range sorted {
		s.used = max(s.used, w.Used)
		var renews time.Time
		if !w.Resets.IsZero() {
			renews = w.Resets.Truncate(time.Hour)
		}
		s.renews = append(s.renews, renews)
	}
	return s
}

func compareRenewals(a, b []time.Time) int {
	for k := 0; k < len(a) || k < len(b); k++ {
		var x, y time.Time
		if k < len(a) {
			x = a[k]
		}
		if k < len(b) {
			y = b[k]
		}
		switch {
		case x.Equal(y):
			continue
		case x.IsZero():
			return 1
		case y.IsZero():
			return -1
		}
		return x.Compare(y)
	}
	return 0
}
