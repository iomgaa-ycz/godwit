package admin

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type mySourcesAnswer struct {
	SnapshotAt string           `json:"snapshot_at"`
	Summary    mySourcesSummary `json:"summary"`
	Sources    []mySource       `json:"sources"`
}

type mySourcesSummary struct {
	Total          int `json:"total"`
	ScopedCallable int `json:"scoped_callable"`
}

type mySource struct {
	ID                string            `json:"id"`
	Preset            *string           `json:"preset"`
	MatchedSourceTags []string          `json:"matched_source_tags"`
	Models            []string          `json:"models"`
	State             string            `json:"state"`
	ScopedCallable    bool              `json:"scoped_callable"`
	CooldownUntil     *string           `json:"cooldown_until"`
	ModelCooldowns    []myModelCooldown `json:"model_cooldowns"`
	BreakerState      string            `json:"breaker_state"`
	Admission         mySourceAdmission `json:"admission"`
}

type myModelCooldown struct {
	Model string  `json:"model"`
	Until *string `json:"until"`
}

type mySourceAdmission struct {
	Active int `json:"active"`
	Queued int `json:"queued"`
}

func cooldownTime(until, now time.Time) *string {
	if !until.After(now) {
		return nil
	}
	text := millisTime(until)
	return &text
}

func (s memberScope) source(a engine.AdminAccount, list []preset, now time.Time) mySource {
	matched := presetFor(list, a.Adapter, a.Settings)
	out := mySource{
		ID: a.ID, MatchedSourceTags: store.MatchedSourceTags(a.ID, s.tags[a.ID], s.access), Models: s.models(a.Models),
		State: deriveState(a, matched, now).State, ScopedCallable: a.Callable && len(s.models(a.Servable)) > 0,
		CooldownUntil: cooldownTime(a.CooldownUntil, now), ModelCooldowns: []myModelCooldown{}, BreakerState: breakerJSON(a.Breaker).State,
		Admission: mySourceAdmission{Active: a.Admission.InFlight, Queued: a.Admission.Queued},
	}
	if matched != nil {
		out.Preset = optional(matched.ID)
	}
	for model, until := range a.ModelCooldowns {
		if text := cooldownTime(until, now); text != nil && s.access.AllowsModel(model) {
			out.ModelCooldowns = append(out.ModelCooldowns, myModelCooldown{Model: model, Until: text})
		}
	}
	slices.SortFunc(out.ModelCooldowns, func(a, b myModelCooldown) int { return strings.Compare(a.Model, b.Model) })
	return out
}

func (h *Handler) readMySources(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	now, scope, list := h.now(), h.memberScope(args.who), presets()
	answer := mySourcesAnswer{SnapshotAt: snapshotTime(now), Sources: []mySource{}}
	for _, a := range h.backend.AdminAccounts(now) {
		if !scope.sees(a.ID) {
			continue
		}
		source := scope.source(a, list, now)
		answer.Sources = append(answer.Sources, source)
		answer.Summary.Total++
		if source.ScopedCallable {
			answer.Summary.ScopedCallable++
		}
	}
	slices.SortFunc(answer.Sources, func(a, b mySource) int { return strings.Compare(a.ID, b.ID) })
	writeJSON(w, 200, answer)
}
