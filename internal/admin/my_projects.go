package admin

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type myProject struct {
	Name           string            `json:"name"`
	IsPersonal     bool              `json:"is_personal"`
	Origin         string            `json:"origin"`
	Policy         *string           `json:"policy"`
	Deadline       *string           `json:"deadline"`
	MaxConcurrency *int              `json:"max_concurrency"`
	QueueLimit     *int              `json:"queue_limit"`
	QueueWaitS     *int              `json:"queue_wait_s"`
	Models         []string          `json:"models"`
	OwnSummary     *myProjectSummary `json:"own_summary"`
}

type myProjectSummary struct {
	From              string             `json:"from"`
	To                string             `json:"to"`
	Calls             int                `json:"calls"`
	Recovered         int                `json:"recovered"`
	NotRecovered      int                `json:"not_recovered"`
	Usage             map[string]myUsage `json:"usage"`
	ListCostMicros    *int64             `json:"list_cost_micros"`
	ListUnpricedCalls *int               `json:"list_unpriced_calls"`
	CostMissingCalls  *int               `json:"cost_missing_calls"`
	currencyJSON
}

func (s memberScope) projectModels(allowed []string) []string {
	switch {
	case allowed != nil:
		return s.models(allowed)
	case s.access.ModelsAll:
		return nil
	}
	return append([]string{}, slices.Sorted(maps.Keys(s.access.Models))...)
}

func (h *Handler) ownKeyIDs(userID string) *[]string {
	ids := []string{}
	for _, k := range h.store.ListUserKeys(userID, true) {
		ids = append(ids, k.ID)
	}
	slices.Sort(ids)
	return &ids
}

func (h *Handler) mayUseProject(who principal, name string) bool {
	return name == store.PersonalProjectName(who.user.Username) ||
		slices.ContainsFunc(h.store.ListUserMemberships(who.user.ID), func(m store.Membership) bool { return m.ProjectName == name })
}

func (h *Handler) ownSummaries(ctx context.Context, who principal, project string, now time.Time) func(string) *myProjectSummary {
	none := func(string) *myProjectSummary { return nil }
	from, display := now.UTC().Add(-defaultWindow), h.display(now)
	result, err := h.queryLedger(ctx, ledgerapi.Request{
		Kind: "stats", Window: ledgerapi.Window{From: from, Until: now.UTC()}, UntilGiven: true, Dimension: "project", Currency: display.Currency,
		Filter: ledgerapi.Filter{Project: project, KeyIDs: h.ownKeyIDs(who.user.ID)},
	})
	switch {
	case err == nil:
	case ctx.Err() != nil, errors.Is(err, ErrLedgerUnavailable), errors.Is(err, ledgerapi.ErrNotReady):
		return none
	default:
		h.count("ledger_failed")
		h.log.Error("management ledger query failed", "error", err)
		return none
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return none
	}
	groups := map[string]ledgerapi.Group{}
	for _, g := range result.Groups {
		if !g.KeyNull {
			groups[g.Key] = g
		}
	}
	return func(name string) *myProjectSummary {
		g := groups[name]
		own := myMetricsOf(b.metrics(g, false))
		return &myProjectSummary{
			From: snapshotTime(from), To: snapshotTime(now), Calls: g.Calls,
			Recovered: g.Segments["recovered"], NotRecovered: g.Segments["not_recovered"], Usage: own.Usage,
			ListCostMicros: own.ListCostMicros, ListUnpricedCalls: own.ListUnpricedCalls, CostMissingCalls: own.CostMissingCalls, currencyJSON: currencyOf(display),
		}
	}
}

func (s memberScope) project(p projectFacts, summary *myProjectSummary) myProject {
	return myProject{
		Name: p.name, IsPersonal: p.personal(), Origin: p.origin, Policy: optional(p.settings.Policy), Deadline: optional(p.settings.Deadline),
		MaxConcurrency: p.settings.MaxConcurrency, QueueLimit: p.settings.QueueLimit, QueueWaitS: p.settings.QueueWaitS,
		Models: s.projectModels(p.settings.Models), OwnSummary: summary,
	}
}

func (h *Handler) readMyProjects(w http.ResponseWriter, r *http.Request, args routeArgs) {
	book, ok := h.projectBook()
	if !ok {
		h.unreadable(w)
		return
	}
	ctx, now, scope := r.Context(), h.now(), h.memberScope(args.who)
	summary := h.ownSummaries(ctx, args.who, "", now)
	items := []myProject{}
	add := func(name string) {
		if p, ok := book.find(name); ok {
			items = append(items, scope.project(p, summary(name)))
		}
	}
	add(store.PersonalProjectName(args.who.user.Username))
	for _, m := range h.store.ListUserMemberships(args.who.user.ID) {
		add(m.ProjectName)
	}
	slices.SortFunc(items, func(a, b myProject) int { return strings.Compare(a.Name, b.Name) })
	writeJSONUnlessCancelled(ctx, w, 200, map[string]any{"projects": items})
}

func (h *Handler) readMyProject(w http.ResponseWriter, r *http.Request, args routeArgs) {
	book, ok := h.projectBook()
	if !ok {
		h.unreadable(w)
		return
	}
	name := args.Path("name")
	if !h.mayUseProject(args.who, name) {
		writeError(w, 404, "not_found")
		return
	}
	p, ok := book.find(name)
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	ctx, now := r.Context(), h.now()
	writeJSONUnlessCancelled(ctx, w, 200, h.memberScope(args.who).project(p, h.ownSummaries(ctx, args.who, name, now)(name)))
}
