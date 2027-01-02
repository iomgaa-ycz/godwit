package admin

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

type (
	CallSource interface {
		AdminCalls(context.Context, time.Time) ([]ledgerapi.AdminCall, error)
		ProcessStart() time.Time
	}

	GatewayView interface {
		Release()
		DetailLimit() int
		Flags() engine.AdminFlags
		Models() []engine.AdminModel
		Policies() []engine.AdminPolicy
		Projects() []engine.AdminProject
		AuthPlugins() []string
		Members() []string
		Service(string) (string, any, bool)
		ModelsWithoutCallable(time.Time) []string
	}

	ManifestSource interface {
		Manifests() []pluginrt.ManifestInfo
	}

	ReloadLog interface {
		LastReload() (watcher.LastReload, bool)
	}

	ReadConfig struct {
		Version    string
		ConfigPath string
		DataDir    string
		Listen     string
		Calls      CallSource
		Gateway    func() GatewayView
		Plugins    ManifestSource
		Reloads    ReloadLog
		Events     func() ledgerapi.EventConfig

		projectAccounts func([]engine.AdminAccount, time.Time) []accountStatus
	}
)

func (c ReadConfig) apply(h *Handler) {
	h.reads = c
}

func (c ReadConfig) ready() bool {
	return c.Calls != nil && c.Gateway != nil && c.Plugins != nil && c.Reloads != nil && c.Events != nil
}

func millisTime(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format(recordLayout)
}

type lastReloadView struct {
	Results     []watcher.SourceResult `json:"results"`
	WatchErrors []string               `json:"watch_errors"`
	At          string                 `json:"at"`
}

type statusAccounts struct {
	Total       int      `json:"total"`
	Callable    int      `json:"callable"`
	NeedsPerson []string `json:"needs_person"`
}

type statusAnswer struct {
	Version               string          `json:"version"`
	ProcessStart          string          `json:"process_start"`
	SnapshotAt            string          `json:"snapshot_at"`
	InFlight              int             `json:"in_flight"`
	Queued                int             `json:"queued"`
	Accounts              statusAccounts  `json:"accounts"`
	ModelsWithoutCallable []string        `json:"models_without_callable"`
	RunningProjects       []string        `json:"running_projects"`
	LastReload            *lastReloadView `json:"last_reload"`
}

func (h *Handler) unreadable(w http.ResponseWriter) {
	h.log.Error("management read dependencies are not configured")
	writeError(w, 500, "internal_error")
}

type serviceGate struct {
	GatewayView
	ctx context.Context
}

func (v serviceGate) Service(name string) (string, any, bool) {
	if v.ctx.Err() != nil {
		return "", nil, false
	}
	provider, service, ok := v.GatewayView.Service(name)
	return provider, service, ok && v.ctx.Err() == nil
}

func runSteps(ctx context.Context, steps ...func() bool) bool {
	for _, step := range steps {
		if ctx.Err() != nil || !step() {
			return false
		}
	}
	return true
}

func (h *Handler) readStatus(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	if !h.reads.ready() {
		h.unreadable(w)
		return
	}
	ctx := r.Context()
	now := h.now()
	var (
		calls    []ledgerapi.AdminCall
		view     GatewayView
		snapshot []engine.AdminAccount
		accounts []accountStatus
		answer   statusAnswer
	)
	defer func() {
		if view != nil {
			view.Release()
		}
	}()
	project := h.reads.projectAccounts
	if project == nil {
		project = h.accountViews
	}
	done := runSteps(ctx,
		func() bool {
			var err error
			if calls, err = h.reads.Calls.AdminCalls(ctx, now); err != nil {
				if ctx.Err() == nil {
					h.log.Error("in-flight call read failed")
					writeError(w, 500, "internal_error")
				}
				return false
			}
			return true
		},
		func() bool { view = h.reads.Gateway(); return true },
		func() bool {
			answer = statusAnswer{
				Version: h.reads.Version, ProcessStart: snapshotTime(h.reads.Calls.ProcessStart()), SnapshotAt: snapshotTime(now),
				Accounts: statusAccounts{NeedsPerson: []string{}},
			}
			return true
		},
		func() bool {
			answer.ModelsWithoutCallable = view.ModelsWithoutCallable(now)
			if answer.ModelsWithoutCallable == nil {
				answer.ModelsWithoutCallable = []string{}
			}
			answer.Queued, answer.InFlight, answer.RunningProjects = tallyCalls(calls)
			return true
		},
		func() bool { snapshot = h.backend.AdminAccounts(now); return true },
		func() bool { accounts = project(snapshot, now); return true },
		func() bool {
			last, ok := h.reads.Reloads.LastReload()
			if ok {
				answer.LastReload = &lastReloadView{Results: nonNilResults(last.Result.Results), WatchErrors: nonNilStrings(last.Result.WatchErrors), At: millisTime(last.At)}
			}
			return true
		},
	)
	if !done {
		return
	}
	for _, a := range accounts {
		answer.Accounts.Total++
		if a.Callable {
			answer.Accounts.Callable++
		}
		if a.NeedsPerson {
			answer.Accounts.NeedsPerson = append(answer.Accounts.NeedsPerson, a.ID)
		}
	}
	slices.Sort(answer.Accounts.NeedsPerson)
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func isInFlight(phase ledgerapi.Phase) bool { return phase != ledgerapi.PhaseQueued }

func tallyCalls(calls []ledgerapi.AdminCall) (queued, inFlight int, running []string) {
	projects := map[string]struct{}{}
	for _, call := range calls {
		if isInFlight(call.Phase) {
			inFlight++
		} else {
			queued++
		}
		if call.Project != "" {
			projects[call.Project] = struct{}{}
		}
	}
	running = make([]string, 0, len(projects))
	for project := range projects {
		running = append(running, project)
	}
	slices.Sort(running)
	return queued, inFlight, running
}

func nonNilResults(v []watcher.SourceResult) []watcher.SourceResult {
	if v == nil {
		return []watcher.SourceResult{}
	}
	return v
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

type configModel struct {
	Model    string   `json:"model"`
	Strategy *string  `json:"strategy"`
	Fallback []string `json:"fallback"`
	Policy   string   `json:"policy"`
	Policies []string `json:"policies"`
}

type configPolicy struct {
	Name    string          `json:"name"`
	Base    *string         `json:"base"`
	Builtin bool            `json:"builtin"`
	Plugin  *string         `json:"plugin"`
	Table   policyTableView `json:"table"`
}

type slowFirstTokenView struct {
	Enabled   bool   `json:"enabled"`
	Threshold string `json:"threshold"`
}

type eventBudgetView struct {
	Records      int `json:"records"`
	Fragments    int `json:"fragments"`
	Associations int `json:"associations"`
	Summaries    int `json:"summaries"`
	Inflight     int `json:"inflight"`
	DetailItems  int `json:"detail_items"`
	Edges        int `json:"edges"`
	Hits         int `json:"hits"`
	Groups       int `json:"groups"`
	OutputBytes  int `json:"output_bytes"`
}

type eventsView struct {
	SlowFirstToken slowFirstTokenView `json:"slow_first_token"`
	MergeGap       string             `json:"merge_gap"`
	Running        bool               `json:"running"`
	Budget         eventBudgetView    `json:"budget"`
}

func eventsJSON(c ledgerapi.EventConfig) eventsView {
	b := c.Budget
	return eventsView{
		SlowFirstToken: slowFirstTokenView{Enabled: c.SlowFirstToken.Enabled, Threshold: c.SlowFirstToken.Threshold.String()},
		MergeGap:       c.MergeGap.String(), Running: c.InFlight,
		Budget: eventBudgetView{b.Records, b.Fragments, b.Associations, b.Summaries, b.Inflight, b.DetailItems, b.Edges, b.Hits, b.Groups, b.OutputBytes},
	}
}

type configAnswer struct {
	ConfigPath          string          `json:"config_path"`
	AccountsDir         string          `json:"accounts_dir"`
	Listen              string          `json:"listen"`
	Models              []configModel   `json:"models"`
	Policies            []configPolicy  `json:"policies"`
	Projects            []configProject `json:"projects"`
	Keys                []configKey     `json:"keys"`
	AuthPlugins         []string        `json:"auth_plugins"`
	KeysListed          bool            `json:"keys_listed"`
	KeysComplete        bool            `json:"keys_complete"`
	KeysError           *string         `json:"keys_error"`
	BYOK                bool            `json:"byok"`
	ProxySet            bool            `json:"proxy_set"`
	ForwardAllHeaders   bool            `json:"forward_all_headers"`
	ExposeAccountHeader bool            `json:"expose_account_headers"`
	Records             struct {
		DetailLimit int `json:"detail_limit"`
	} `json:"records"`
	Events eventsView `json:"events"`
}

type configProject struct {
	Name           string   `json:"name"`
	Origin         string   `json:"origin"`
	Policy         *string  `json:"policy"`
	Deadline       *string  `json:"deadline"`
	Models         []string `json:"models"`
	MaxConcurrency *int     `json:"max_concurrency"`
	QueueLimit     *int     `json:"queue_limit"`
	QueueWaitS     *int     `json:"queue_wait_s"`
	Accounts       []string `json:"accounts"`
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func projectOrigin(p engine.AdminProject) string {
	if p.Stored {
		return store.OriginStore
	}
	return store.OriginConfig
}

func (h *Handler) readConfig(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	if !h.reads.ready() {
		h.unreadable(w)
		return
	}
	ctx := r.Context()
	var (
		view    GatewayView
		builtin map[string]bool
		flags   engine.AdminFlags
		answer  = configAnswer{Models: []configModel{}, Policies: []configPolicy{}, Projects: []configProject{}}
	)
	defer func() {
		if view != nil {
			view.Release()
		}
	}()
	done := runSteps(ctx,
		func() bool { view = h.reads.Gateway(); return true },
		func() bool { builtin = h.builtinPlugins(); return true },
		func() bool { flags = view.Flags(); return true },
		func() bool { answer.AuthPlugins = view.AuthPlugins(); return true },
		func() bool { answer.Events = eventsJSON(h.reads.Events()); return true },
		func() bool { answer.Records.DetailLimit = view.DetailLimit(); return true },
		func() bool {
			for _, m := range view.Models() {
				answer.Models = append(answer.Models, configModel{Model: m.Model, Strategy: optional(m.Strategy), Fallback: m.Fallback, Policy: m.Policy, Policies: m.Policies})
			}
			return true
		},
		func() bool {
			for _, p := range view.Policies() {
				answer.Policies = append(answer.Policies, configPolicy{
					Name: p.Name, Base: optional(p.Base), Plugin: optional(p.Plugin),
					Builtin: p.Plugin == "" && p.Base == "" || p.Plugin != "" && builtin[p.Plugin], Table: policyTableJSON(p.Table),
				})
			}
			return true
		},
		func() bool {
			for _, p := range view.Projects() {
				project := configProject{
					Name: p.Name, Origin: projectOrigin(p), Policy: optional(p.Policy), Models: p.Models,
					MaxConcurrency: p.MaxConcurrency, QueueLimit: p.QueueLimit, QueueWaitS: p.QueueWaitS, Accounts: p.Accounts,
				}
				if p.Deadline != nil {
					text := deadlineText(*p.Deadline)
					project.Deadline = &text
				}
				answer.Projects = append(answer.Projects, project)
			}
			slices.SortFunc(answer.Projects, func(a, b configProject) int { return strings.Compare(a.Name, b.Name) })
			return true
		},
		func() bool {
			report := h.readKeys(ctx, serviceGate{view, ctx}, answer.AuthPlugins)
			answer.Keys, answer.KeysListed, answer.KeysComplete, answer.KeysError = report.Keys, report.Listed, report.Complete, report.Error
			return true
		},
	)
	if !done {
		return
	}
	answer.ConfigPath = h.reads.ConfigPath
	answer.AccountsDir = filepath.Join(h.reads.DataDir, config.AccountsDir) + string(filepath.Separator)
	answer.Listen = h.reads.Listen
	answer.BYOK, answer.ProxySet, answer.ForwardAllHeaders, answer.ExposeAccountHeader = flags.AllowDirectKeys, flags.ProxySet, flags.ForwardAllHeaders, flags.ExposeAccountHeader
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func (h *Handler) builtinPlugins() map[string]bool {
	out := map[string]bool{}
	for _, m := range h.reads.Plugins.Manifests() {
		out[m.ID] = m.Builtin
	}
	return out
}

type pluginView struct {
	ID      string `json:"id"`
	Builtin bool   `json:"builtin"`
	Enabled bool   `json:"enabled"`
}

type slotView struct {
	Slot    string       `json:"slot"`
	OnPath  bool         `json:"on_path"`
	Plugins []pluginView `json:"plugins"`
}

func projectPluginSlots(members []string, manifests []pluginrt.ManifestInfo) []slotView {
	enabled := map[string]bool{}
	for _, id := range members {
		enabled[id] = true
	}
	table := pluginrt.SlotTable()
	slots := make([]slotView, 0, len(table))
	for _, info := range table {
		item := slotView{Slot: info.Name, OnPath: info.OnPath, Plugins: []pluginView{}}
		for _, m := range manifests {
			if slices.Contains(m.Slots, info.Name) {
				item.Plugins = append(item.Plugins, pluginView{ID: m.ID, Builtin: m.Builtin, Enabled: enabled[m.ID]})
			}
		}
		slices.SortStableFunc(item.Plugins, func(a, b pluginView) int { return strings.Compare(a.ID, b.ID) })
		slots = append(slots, item)
	}
	return slots
}

func (h *Handler) readPlugins(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	if !h.reads.ready() {
		h.unreadable(w)
		return
	}
	ctx := r.Context()
	var (
		view      GatewayView
		members   []string
		manifests []pluginrt.ManifestInfo
	)
	defer func() {
		if view != nil {
			view.Release()
		}
	}()
	done := runSteps(ctx,
		func() bool { view = h.reads.Gateway(); return true },
		func() bool { members = view.Members(); return true },
		func() bool { manifests = h.reads.Plugins.Manifests(); return true },
	)
	if !done {
		return
	}
	writeJSONUnlessCancelled(ctx, w, 200, map[string]any{"slots": projectPluginSlots(members, manifests)})
}
