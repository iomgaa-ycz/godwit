package admin

import (
	"net/http"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type capabilitiesActor struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type capabilitiesFeatures struct {
	Ledger  bool `json:"ledger"`
	Events  bool `json:"events"`
	Team    bool `json:"team"`
	Pricing bool `json:"pricing"`
	Budgets bool `json:"budgets"`
}

type capabilitiesAnswer struct {
	Initialized        bool                 `json:"initialized"`
	Authenticated      bool                 `json:"authenticated"`
	MustChangePassword bool                 `json:"must_change_password"`
	Actor              *capabilitiesActor   `json:"actor"`
	Features           capabilitiesFeatures `json:"features"`
	Permissions        []string             `json:"permissions"`
}

var singleAdminPermissions = []string{
	"accounts.manage",
	"accounts.read_all",
	"calls.read_all",
	"gateway.read",
	"gateway.reload",
	"projects.read_all",
}

func ledgerFeatureEnabled(slots []slotView, view GatewayView) bool {
	var observers []pluginView
	for _, s := range slots {
		if s.Slot == "observer" {
			observers = s.Plugins
			break
		}
	}
	for _, p := range observers {
		if p.Enabled && p.ID == "ledger" {
			return true
		}
	}
	provider, service, ok := view.Service(ledgerapi.ServiceName)
	if !ok {
		return false
	}
	if _, typed := service.(ledgerapi.Service); !typed {
		return false
	}
	for _, p := range observers {
		if p.Enabled && p.ID == provider {
			return true
		}
	}
	return false
}

func projectCapabilitiesFeatures(slots []slotView, view GatewayView, eventsCfg ledgerapi.EventConfig) capabilitiesFeatures {
	ledger := ledgerFeatureEnabled(slots, view)
	return capabilitiesFeatures{
		Ledger:  ledger,
		Events:  ledger && eventsCfg.Validate() == nil,
		Team:    false,
		Pricing: false,
		Budgets: false,
	}
}

func (h *Handler) readCapabilities(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	if !h.reads.ready() {
		h.unreadable(w)
		return
	}
	ctx := r.Context()
	var (
		view      GatewayView
		members   []string
		manifests []pluginrt.ManifestInfo
		eventsCfg ledgerapi.EventConfig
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
		func() bool { eventsCfg = h.reads.Events(); return true },
	)
	if !done {
		return
	}
	slots := projectPluginSlots(members, manifests)
	answer := capabilitiesAnswer{
		Initialized:        true,
		Authenticated:      true,
		MustChangePassword: false,
		Actor:              nil,
		Features:           projectCapabilitiesFeatures(slots, view, eventsCfg),
		Permissions:        slices.Clone(singleAdminPermissions),
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}
