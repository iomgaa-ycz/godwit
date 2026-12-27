package admin

import (
	"math"
	"regexp"
	"strconv"
	"time"
)

const defaultWindow = 7 * 24 * time.Hour

var (
	lastPeriod  = regexp.MustCompile(`^last:([1-9][0-9]{0,17})([smhd])$`)
	datePeriod  = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})\.\.([0-9]{4}-[0-9]{2}-[0-9]{2})$`)
	periodUnits = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}
)

type timeWindow struct {
	from, until  time.Time
	requested    time.Time
	hasRequested bool
	period       *string
}

type windowJSON struct {
	From          string  `json:"from"`
	To            string  `json:"to"`
	RequestedFrom *string `json:"requested_from"`
	Period        *string `json:"period"`
	Clipped       bool    `json:"clipped"`
}

func (h *Handler) location() *time.Location {
	if h.calls.Location == nil {
		return time.Local
	}
	return h.calls.Location
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

var instantPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseInstant(text string) (time.Time, bool) {
	if !instantPattern.MatchString(text) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, text)
	return t.UTC(), err == nil && representable(t.UTC())
}

func representable(t time.Time) bool { return t.Year() >= 0 && t.Year() <= 9999 }

func parseWindow(q queryValues, now time.Time, loc *time.Location) (timeWindow, bool) {
	now = now.UTC()
	var start, end time.Time
	startText, hasStart := q.String("start_time")
	endText, hasEnd := q.String("end_time")
	var ok bool
	if hasStart {
		if start, ok = parseInstant(startText); !ok {
			return timeWindow{}, false
		}
	}
	if hasEnd {
		if end, ok = parseInstant(endText); !ok {
			return timeWindow{}, false
		}
	}
	defaultFrom := now.Add(-defaultWindow)
	if hasStart && start.After(now) || hasStart && hasEnd && !start.Before(end) || !hasStart && hasEnd && !defaultFrom.Before(end) {
		return timeWindow{}, false
	}
	period, hasPeriod := q.String("period")
	if hasPeriod {
		w, ok := periodWindow(period, now, loc)
		if !ok {
			return timeWindow{}, false
		}
		w.period = &period
		return w, true
	}
	switch {
	case hasStart && hasEnd:
		return timeWindow{from: start, until: earliest(end, now), requested: start, hasRequested: true}, true
	case hasStart:
		return timeWindow{from: start, until: now, requested: start, hasRequested: true}, true
	case hasEnd:
		return timeWindow{from: defaultFrom, until: earliest(end, now), requested: defaultFrom, hasRequested: true}, true
	}
	return timeWindow{from: defaultFrom, until: now}, true
}

func periodWindow(period string, now time.Time, loc *time.Location) (timeWindow, bool) {
	switch period {
	case "all":
		return timeWindow{until: now}, true
	case "today":
		y, m, d := now.In(loc).Date()
		from := time.Date(y, m, d, 0, 0, 0, 0, loc).UTC()
		return timeWindow{from: from, until: now, requested: from, hasRequested: true}, true
	case "7d", "30d":
		days, _ := strconv.Atoi(period[:len(period)-1])
		from := now.Add(-time.Duration(days) * 24 * time.Hour)
		return timeWindow{from: from, until: now, requested: from, hasRequested: true}, true
	}
	if m := lastPeriod.FindStringSubmatch(period); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		unit := periodUnits[m[2]]
		if err != nil || n > math.MaxInt64/int64(unit) {
			return timeWindow{}, false
		}
		from := now.Add(-time.Duration(n) * unit)
		return timeWindow{from: from, until: now, requested: from, hasRequested: true}, true
	}
	if m := datePeriod.FindStringSubmatch(period); m != nil {
		first, err1 := time.ParseInLocation(time.DateOnly, m[1], loc)
		last, err2 := time.ParseInLocation(time.DateOnly, m[2], loc)
		if err1 != nil || err2 != nil || last.Before(first) {
			return timeWindow{}, false
		}
		from, to := first.UTC(), last.AddDate(0, 0, 1).UTC()
		if !representable(from) || !representable(to) {
			return timeWindow{}, false
		}
		return timeWindow{from: from, until: earliest(to, now), requested: from, hasRequested: true}, !from.After(now)
	}
	return timeWindow{}, false
}

func (w timeWindow) answer(from, until, now time.Time) windowJSON {
	out := windowJSON{Period: w.period}
	if w.from.IsZero() && from.IsZero() {
		if until.IsZero() {
			until = now
		}
		from = until
	}
	if w.until.IsZero() {
		until = w.until
	}
	out.From, out.To = snapshotTime(from), snapshotTime(until)
	if w.hasRequested {
		text := snapshotTime(w.requested)
		out.RequestedFrom = &text
	}
	out.Clipped = (w.hasRequested || !w.from.IsZero()) && from.After(w.from)
	return out
}
