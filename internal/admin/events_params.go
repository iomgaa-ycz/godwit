package admin

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const eventKindLimit = 5

var eventIDPattern = regexp.MustCompile(`^ev-[a-z_]+-[0-9]{13}-[0-9a-f]{32}$`)

func eventListParams() []queryParam {
	out := append(textParams("account", "model", "project", "kind", "period", "start_time", "end_time"), boolParams("ongoing")...)
	return append(out, spec("sort_by", queryEnum, "start", "end"), spec("order", queryEnum, "asc", "desc"), minimum("offset", 0), ranged("limit", 1, 500))
}

type eventQuery struct {
	window  timeWindow
	request ledgerapi.Request
	offset  int
	limit   int
}

func validEventID(id string) bool {
	return eventIDPattern.MatchString(id) && slices.Contains(ledgerapi.PoolEventKinds(), strings.Split(id, "-")[1])
}

func parseEventKinds(text string) ([]string, bool) {
	kinds := strings.Split(text, ",")
	if len(kinds) > eventKindLimit {
		return nil, false
	}
	for _, kind := range kinds {
		if !slices.Contains(ledgerapi.PoolEventKinds(), kind) {
			return nil, false
		}
	}
	return kinds, true
}

func parseEventQuery(q queryValues, now time.Time, loc *time.Location) (eventQuery, bool) {
	var out eventQuery
	var ok bool
	if out.window, ok = parseWindow(q, now, loc); !ok {
		return out, false
	}
	event := &ledgerapi.EventQuery{}
	if text, has := q.String("kind"); has {
		if event.Kinds, ok = parseEventKinds(text); !ok {
			return out, false
		}
	}
	if v, has := q.Bool("ongoing"); has {
		event.Ongoing = &v
	}
	sortBy, has := q.String("sort_by")
	if !has {
		sortBy = "start"
	}
	filter := ledgerapi.Filter{Account: q["account"], Model: q["model"]}
	if filter.Project, filter.ProjectNone = projectFilter(q, "project"); filter.ProjectNone {
		filter.Project = ""
	}
	out.offset, out.limit = integerOr(q, "offset", 0), integerOr(q, "limit", 100)
	out.request = ledgerapi.Request{
		Kind: ledgerapi.KindPoolEvents, Window: ledgerapi.Window{From: out.window.from, Until: out.window.until}, Filter: filter,
		Sort: sortBy, Desc: q["order"] != "asc", Offset: out.offset, Limit: out.limit, Event: event,
	}
	return out, true
}
