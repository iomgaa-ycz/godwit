package budgets

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
)

const (
	daysPerWeek    = 7
	secondsPerHour = 3600
)

func cycleAt(cycle string, hours int, zone *time.Location, at time.Time) (start, end time.Time) {
	if cycle == budgetsapi.CycleHours {
		length := int64(hours) * secondsPerHour
		first := at.Unix() / length * length
		return time.Unix(first, 0).UTC(), time.Unix(first+length, 0).UTC()
	}
	year, month, day := at.In(zone).Date()
	first := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	switch cycle {
	case budgetsapi.CycleWeek:
		sinceMonday := (int(first.Weekday()) + daysPerWeek - int(time.Monday)) % daysPerWeek
		first = first.AddDate(0, 0, -sinceMonday)
	case budgetsapi.CycleMonth:
		first = first.AddDate(0, 0, 1-day)
	}
	next := nextCycle(cycle, first)
	start, end = midnight(first, zone), midnight(next, zone)
	if !at.Before(end) {
		start, end = end, midnight(nextCycle(cycle, next), zone)
	}
	return start, end
}

func nextCycle(cycle string, first time.Time) time.Time {
	switch cycle {
	case budgetsapi.CycleWeek:
		return first.AddDate(0, 0, daysPerWeek)
	case budgetsapi.CycleMonth:
		return first.AddDate(0, 1, 0)
	}
	return first.AddDate(0, 0, 1)
}

func midnight(date time.Time, zone *time.Location) time.Time {
	year, month, day := date.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, zone)
}
