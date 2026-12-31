package admin

import (
	"net/http"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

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
	Actor              *store.Actor         `json:"actor"`
	Features           capabilitiesFeatures `json:"features"`
	Permissions        []string             `json:"permissions"`
}

type restrictedCapabilities struct {
	Initialized        bool        `json:"initialized"`
	Authenticated      bool        `json:"authenticated"`
	MustChangePassword bool        `json:"must_change_password"`
	Actor              store.Actor `json:"actor"`
	Features           struct{}    `json:"features"`
	Permissions        []string    `json:"permissions"`
}

func featureEnabled(slots []slotView, view GatewayView, slot, pluginID, serviceName string, typed func(any) bool) bool {
	enabled := map[string]bool{}
	for _, s := range slots {
		if s.Slot != slot {
			continue
		}
		for _, p := range s.Plugins {
			enabled[p.ID] = p.Enabled
		}
	}
	if enabled[pluginID] {
		return true
	}
	provider, service, ok := view.Service(serviceName)
	return ok && typed(service) && enabled[provider]
}

func ledgerFeatureEnabled(slots []slotView, view GatewayView) bool {
	return featureEnabled(slots, view, "observer", "ledger", ledgerapi.ServiceName, func(service any) bool {
		_, ok := service.(ledgerapi.Service)
		return ok
	})
}

func teamFeatureEnabled(slots []slotView, view GatewayView) bool {
	return featureEnabled(slots, view, "auth", "store-keys", authapi.StoredKeysService, func(service any) bool {
		_, ok := service.(authapi.KeyLister)
		return ok
	})
}

func pricingFeatureEnabled(slots []slotView, view GatewayView) bool {
	return featureEnabled(slots, view, "meter", "pricing", pricingapi.ServiceTable, func(service any) bool {
		_, ok := service.(pricingapi.Table)
		return ok
	})
}

func budgetsFeatureEnabled(slots []slotView, view GatewayView) bool {
	return featureEnabled(slots, view, "meter", "budgets", budgetsapi.ServiceState, func(service any) bool {
		_, ok := service.(budgetsapi.State)
		return ok
	})
}

func projectCapabilitiesFeatures(slots []slotView, view GatewayView, eventsCfg ledgerapi.EventConfig) capabilitiesFeatures {
	ledger := ledgerFeatureEnabled(slots, view)
	return capabilitiesFeatures{
		Ledger:  ledger,
		Events:  ledger && eventsCfg.Validate() == nil,
		Team:    teamFeatureEnabled(slots, view),
		Pricing: pricingFeatureEnabled(slots, view),
		Budgets: budgetsFeatureEnabled(slots, view),
	}
}

func (h *Handler) readCapabilities(w http.ResponseWriter, r *http.Request, args routeArgs) {
	actor := args.who.user.Actor()
	if args.who.user.MustChangePassword {
		writeJSON(w, 200, restrictedCapabilities{Initialized: true, Authenticated: true, MustChangePassword: true, Actor: actor, Permissions: []string{"auth.change_own_password"}})
		return
	}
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
		Actor:              &actor,
		Features:           projectCapabilitiesFeatures(slots, view, eventsCfg),
		Permissions:        args.who.permissions,
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}
