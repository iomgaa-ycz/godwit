package admin

import (
	"cmp"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func timestamp(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

const snapshotLayout = "2006-01-02T15:04:05.000000000Z"

func snapshotTime(t time.Time) string { return t.UTC().Format(snapshotLayout) }

type quotaWindow struct {
	Name   string   `json:"name"`
	Used   float64  `json:"used_percent"`
	Resets *string  `json:"resets_at"`
	Span   *float64 `json:"span_seconds"`
}
type quotaBalance struct {
	Currency string `json:"currency"`
	Total    string `json:"total"`
	Granted  string `json:"granted"`
	ToppedUp string `json:"topped_up"`
}
type quota struct {
	Balances []quotaBalance `json:"balances,omitempty"`
	Observed *string        `json:"observed_at"`
	Windows  []quotaWindow  `json:"windows"`
}

func quotaJSON(q *contract.QuotaRecord) *quota {
	if q == nil {
		return nil
	}
	out := &quota{Observed: timestamp(q.ObservedAt), Windows: []quotaWindow{}}
	for _, w := range q.Windows {
		v := quotaWindow{Name: w.Name, Used: w.Used, Resets: timestamp(w.Resets)}
		if w.Span > 0 {
			s := w.Span.Seconds()
			v.Span = &s
		}
		out.Windows = append(out.Windows, v)
	}
	for _, b := range q.Balances {
		out.Balances = append(out.Balances, quotaBalance{b.Currency, b.Total, b.Granted, b.ToppedUp})
	}
	return out
}

type breakerStatus struct {
	State       string   `json:"state"`
	OpenUntil   *string  `json:"open_until"`
	Consecutive int      `json:"consecutive_failures"`
	Samples     int      `json:"samples"`
	Failures    int      `json:"failures"`
	Health      *float64 `json:"health"`
}

func breakerJSON(b *breaker.Status) breakerStatus {
	out := breakerStatus{State: "closed"}
	if b == nil {
		return out
	}
	switch b.State {
	case breaker.Open:
		out.State = "open"
		out.OpenUntil = timestamp(b.Until)
	case breaker.HalfOpen:
		out.State = "half_open"
	}
	out.Consecutive, out.Samples, out.Failures = b.Consecutive, b.Samples, b.Failures
	v := b.Health
	out.Health = &v
	return out
}

type discoveryStatus struct {
	Models          []string `json:"models"`
	FetchedAt       *string  `json:"fetched_at"`
	AttemptedAt     *string  `json:"attempted_at"`
	LastError       *string  `json:"last_error"`
	LastErrorStatus *int     `json:"last_error_status"`
}

func discoveryJSON(d *account.DiscoveryStatus) *discoveryStatus {
	if d == nil {
		return nil
	}
	out := &discoveryStatus{FetchedAt: timestamp(d.FetchedAt), AttemptedAt: timestamp(d.AttemptedAt)}
	if len(d.Models) > 0 {
		out.Models = d.Models
	}
	if d.LastError != "" {
		out.LastError = &d.LastError
	}
	if d.LastErrorStatus != 0 {
		status := d.LastErrorStatus
		out.LastErrorStatus = &status
	}
	return out
}

type (
	modelCooldown struct {
		Model string  `json:"model"`
		Until *string `json:"until"`
	}
	admissionStatus struct {
		Active int `json:"active"`
		Queued int `json:"queued"`
	}
	accountLimits struct {
		MaxConcurrency   int `json:"max_concurrency"`
		QueueLimit       int `json:"queue_limit"`
		QueueWaitSeconds int `json:"queue_wait_seconds"`
		MaxRPM           int `json:"max_rpm"`
	}
	accountStatus struct {
		ID               string           `json:"id"`
		Adapter          string           `json:"adapter"`
		SourceTags       []string         `json:"source_tags"`
		Models           []string         `json:"models"`
		ConfiguredModels []string         `json:"configured_models"`
		AutoModels       bool             `json:"auto_models"`
		ExcludeModels    []string         `json:"exclude_models"`
		Discovery        *discoveryStatus `json:"discovery"`
		Generation       uint64           `json:"generation"`
		Cooldown         *string          `json:"cooldown_until"`
		Locked           bool             `json:"credential_locked"`
		ModelCooldowns   []modelCooldown  `json:"model_cooldowns"`
		Quota            *quota           `json:"quota"`
		Breaker          breakerStatus    `json:"breaker"`
		Admission        admissionStatus  `json:"admission"`
		Limits           accountLimits    `json:"limits"`
		Weight           int              `json:"weight"`
		Priority         int              `json:"priority"`
		Preset           *string          `json:"preset"`
		ProxySet         bool             `json:"proxy_set"`
		State            string           `json:"state"`
		StateReason      *string          `json:"state_reason"`
		RecoversAt       *string          `json:"recovers_at"`
		Callable         bool             `json:"callable"`
		NeedsPerson      bool             `json:"needs_person"`
		CanRestoreQuota  bool             `json:"can_restore_quota"`
	}
)

func accountView(a engine.AdminAccount, tags []string, list []preset, now time.Time) accountStatus {
	matched := presetFor(list, a.Adapter, a.Settings)
	derived := deriveState(a, matched, now)
	v := accountStatus{
		ID: a.ID, Adapter: a.Adapter, SourceTags: sortedNames(tags), Models: a.Models, ConfiguredModels: a.ConfiguredModels, AutoModels: a.AutoModels, ExcludeModels: a.ExcludeModels,
		Discovery: discoveryJSON(a.Discovery), Generation: a.Generation, Cooldown: timestamp(a.CooldownUntil), Locked: a.CredentialLocked,
		ModelCooldowns: []modelCooldown{}, Quota: quotaJSON(derived.Quota), Breaker: breakerJSON(a.Breaker), Admission: admissionStatus{Active: a.Admission.InFlight, Queued: a.Admission.Queued},
		Limits: accountLimits{a.Limits.MaxConcurrency, a.Limits.QueueLimit, int(a.Limits.QueueWait / time.Second), a.Limits.MaxRPM},
		Weight: max(a.Weight, 1), Priority: a.Priority, ProxySet: a.ProxySet,
		State: derived.State, StateReason: derived.Reason, Callable: a.Callable, NeedsPerson: derived.NeedsPerson, CanRestoreQuota: a.CanRestoreQuota,
	}
	if matched != nil {
		id := matched.ID
		v.Preset = &id
	}
	if derived.RecoversAt != nil {
		v.RecoversAt = timestamp(*derived.RecoversAt)
	}
	for m, until := range a.ModelCooldowns {
		v.ModelCooldowns = append(v.ModelCooldowns, modelCooldown{m, timestamp(until)})
	}
	if v.Models == nil {
		v.Models = []string{}
	}
	if v.ConfiguredModels == nil {
		v.ConfiguredModels = []string{}
	}
	if v.ExcludeModels == nil {
		v.ExcludeModels = []string{}
	}
	slices.SortFunc(v.ModelCooldowns, func(a, b modelCooldown) int { return cmp.Compare(a.Model, b.Model) })
	return v
}

func (h *Handler) accountViews(accounts []engine.AdminAccount, now time.Time) []accountStatus {
	list, tags := presets(), h.sourceTags()
	out := make([]accountStatus, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, accountView(a, tags[a.ID], list, now))
	}
	return out
}

type counter struct {
	Slot   string `json:"slot"`
	Plugin string `json:"plugin"`
	Event  string `json:"event"`
	Count  uint64 `json:"count"`
}

func counterSlot(slot string) string {
	if slot == hook.SlotTranslate {
		return "translator"
	}
	return slot
}

func countersJSON(counts map[hook.Key]uint64) []counter {
	out := make([]counter, 0, len(counts))
	for k, n := range counts {
		out = append(out, counter{counterSlot(k.Slot), k.PluginID, k.Event, n})
	}
	slices.SortFunc(out, func(a, b counter) int {
		if c := cmp.Compare(a.Slot, b.Slot); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Plugin, b.Plugin); c != 0 {
			return c
		}
		return cmp.Compare(a.Event, b.Event)
	})
	return out
}
