package budgets

import (
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	out, err := time.LoadLocation(name)
	must(t, err)
	return out
}

func moment(t *testing.T, text string) time.Time {
	t.Helper()
	out, err := time.Parse(time.RFC3339Nano, text)
	must(t, err)
	return out
}

func TestCyclesHaveTheWrittenEdges(t *testing.T) {
	for _, tc := range []struct {
		zone, cycle    string
		hours          int
		at, start, end string
	}{
		{"Asia/Shanghai", "day", 0, "2026-12-29T15:59:59.999999999Z", "2026-12-29T00:00:00+08:00", "2026-12-30T00:00:00+08:00"},
		{"Asia/Shanghai", "day", 0, "2026-12-29T16:00:00Z", "2026-12-30T00:00:00+08:00", "2026-12-31T00:00:00+08:00"},
		{"Asia/Shanghai", "week", 0, "2026-12-27T15:59:59Z", "2026-12-21T00:00:00+08:00", "2026-12-28T00:00:00+08:00"},
		{"Asia/Shanghai", "week", 0, "2026-12-30T08:00:00Z", "2026-12-28T00:00:00+08:00", "2027-01-04T00:00:00+08:00"},
		{"Asia/Shanghai", "month", 0, "2026-12-31T16:00:00Z", "2027-01-01T00:00:00+08:00", "2027-02-01T00:00:00+08:00"},
		{"America/New_York", "day", 0, "2026-03-08T12:00:00Z", "2026-03-08T00:00:00-05:00", "2026-03-09T00:00:00-04:00"},
		{"America/New_York", "week", 0, "2026-03-09T03:59:59Z", "2026-03-02T00:00:00-05:00", "2026-03-09T00:00:00-04:00"},
		{"America/New_York", "month", 0, "2028-02-29T12:00:00Z", "2028-02-01T00:00:00-05:00", "2028-03-01T00:00:00-05:00"},
		{"America/New_York", "day", 0, "2028-02-29T12:00:00Z", "2028-02-29T00:00:00-05:00", "2028-03-01T00:00:00-05:00"},
		{"America/Havana", "day", 0, "2026-03-08T03:59:59Z", "2026-03-07T00:00:00-05:00", "2026-03-07T23:00:00-05:00"},
		{"America/Havana", "day", 0, "2026-03-08T04:30:00Z", "2026-03-07T23:00:00-05:00", "2026-03-09T00:00:00-04:00"},
		{"America/Havana", "week", 0, "2026-03-08T12:00:00Z", "2026-03-02T00:00:00-05:00", "2026-03-09T00:00:00-04:00"},
		{"America/Havana", "month", 0, "2026-03-08T04:30:00Z", "2026-03-01T00:00:00-05:00", "2026-04-01T00:00:00-04:00"},
		{"America/Havana", "day", 0, "2026-11-01T05:30:00Z", "2026-11-01T00:00:00-04:00", "2026-11-02T00:00:00-05:00"},
		{"America/Havana", "month", 0, "2026-11-01T04:00:00Z", "2026-11-01T00:00:00-04:00", "2026-12-01T00:00:00-05:00"},
		{"Asia/Shanghai", "hours", 1, "2026-12-30T08:59:59Z", "2026-12-30T08:00:00Z", "2026-12-30T09:00:00Z"},
		{"Asia/Shanghai", "hours", 5, "2026-12-30T08:00:00Z", "2026-12-30T07:00:00Z", "2026-12-30T12:00:00Z"},
		{"America/Havana", "hours", 168, "2026-12-30T08:00:00Z", "2026-12-24T00:00:00Z", "2026-12-31T00:00:00Z"},
	} {
		start, end := cycleAt(tc.cycle, tc.hours, zone(t, tc.zone), moment(t, tc.at))
		if got := [2]string{start.Format(time.RFC3339), end.Format(time.RFC3339)}; got != [2]string{tc.start, tc.end} {
			t.Errorf("%s %s%d at %s = %v, want %s to %s", tc.zone, tc.cycle, tc.hours, tc.at, got, tc.start, tc.end)
		}
	}
}

func TestCyclesFollowOneAnotherWithoutAGap(t *testing.T) {
	for _, name := range []string{"Asia/Shanghai", "America/New_York", "America/Havana", "UTC"} {
		loc := zone(t, name)
		for _, cycle := range []string{"day", "week", "month", "hours"} {
			last, stop := time.Time{}, time.Date(2029, 1, 2, 0, 0, 0, 0, time.UTC)
			for at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); at.Before(stop); at = at.Add(30 * time.Minute) {
				start, end := cycleAt(cycle, 5, loc, at)
				if !start.Before(end) || at.Before(start) || !at.Before(end) {
					t.Fatalf("%s %s: %s is not in %s to %s", name, cycle, at, start, end)
				}
				if !last.IsZero() && !start.Equal(last) {
					if before, edge := cycleAt(cycle, 5, loc, start.Add(-1)); !before.Equal(last) || !edge.Equal(start) {
						t.Fatalf("%s %s: the cycle from %s ends at %s, the next starts at %s", name, cycle, before, edge, start)
					}
				}
				last = start
			}
		}
	}
}
