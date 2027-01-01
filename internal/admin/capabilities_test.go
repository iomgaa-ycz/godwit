package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

type fakeLedgerService struct{}

type ownedKeys struct {
	fakeKeys
	owner string
}

func (k ownedKeys) pluginID() string { return k.owner }

type ownedValue struct{ owner string }

func (v ownedValue) pluginID() string { return v.owner }

func (fakeLedgerService) Query(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
	return ledgerapi.Result{}, nil
}

func TestCapabilitiesSingleAdminShapeAndPermissions(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_capabilities")
	rec := request(t, h, key, "GET", "/admin/v1/capabilities", "", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	var got capabilitiesAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Initialized || !got.Authenticated || got.MustChangePassword || got.Actor == nil || *got.Actor != fixtureUser(t, h).Actor() {
		t.Fatalf("unexpected identity fields: %+v", got)
	}
	wantPerms := []string{
		"accounts.manage", "accounts.read_all", "auth.change_own_password", "auth.manage_own_tokens",
		"budgets.manage", "budgets.read_all", "budgets.read_own", "calls.read_all", "calls.read_own", "gateway.read", "gateway.reload", "keys.manage_all", "keys.manage_own",
		"pricing.manage", "projects.manage", "projects.read_all", "projects.read_own", "sources.read_scoped", "team.manage",
	}
	if !slices.Equal(got.Permissions, wantPerms) || !slices.IsSorted(got.Permissions) {
		t.Fatalf("permissions = %v want %v", got.Permissions, wantPerms)
	}
	if got.Features != (capabilitiesFeatures{}) {
		t.Fatalf("features = %+v want all false", got.Features)
	}
}

func TestCapabilitiesFeaturesShareProjectionWithPluginsAndEventsConfig(t *testing.T) {
	cases := []struct {
		name      string
		manifests []pluginrt.ManifestInfo
		members   []string
		provider  string
		service   any
		stored    any
		events    ledgerapi.EventConfig
		want      capabilitiesFeatures
	}{
		{
			name:   "no observer plugin",
			events: ledgerapi.DefaultEventConfig(),
			want:   capabilitiesFeatures{},
		},
		{
			name:      "ledger registered but disabled",
			manifests: []pluginrt.ManifestInfo{{ID: "ledger", Slots: []string{"observer"}, Builtin: true}},
			events:    ledgerapi.DefaultEventConfig(),
			want:      capabilitiesFeatures{},
		},
		{
			name:      "ledger enabled with valid events config",
			manifests: []pluginrt.ManifestInfo{{ID: "ledger", Slots: []string{"observer"}, Builtin: true}},
			members:   []string{"ledger"},
			events:    ledgerapi.DefaultEventConfig(),
			want:      capabilitiesFeatures{Ledger: true, Events: true},
		},
		{
			name:      "ledger enabled with invalid events config",
			manifests: []pluginrt.ManifestInfo{{ID: "ledger", Slots: []string{"observer"}, Builtin: true}},
			members:   []string{"ledger"},
			events:    ledgerapi.EventConfig{},
			want:      capabilitiesFeatures{Ledger: true, Events: false},
		},
		{
			name:      "non-ledger observer plugin enabled",
			manifests: []pluginrt.ManifestInfo{{ID: "metrics-observer", Slots: []string{"observer"}}},
			members:   []string{"metrics-observer"},
			events:    ledgerapi.DefaultEventConfig(),
			want:      capabilitiesFeatures{},
		},
		{
			name:      "custom observer providing ledger service",
			manifests: []pluginrt.ManifestInfo{{ID: "custom-ledger", Slots: []string{"observer"}}},
			members:   []string{"custom-ledger"},
			provider:  "custom-ledger",
			service:   fakeLedgerService{},
			events:    ledgerapi.DefaultEventConfig(),
			want:      capabilitiesFeatures{Ledger: true, Events: true},
		},
		{
			name:      "stored keys registered but disabled",
			manifests: []pluginrt.ManifestInfo{{ID: "store-keys", Slots: []string{"auth"}, Builtin: true}},
			want:      capabilitiesFeatures{},
		},
		{
			name:      "stored keys enabled",
			manifests: []pluginrt.ManifestInfo{{ID: "store-keys", Slots: []string{"auth"}, Builtin: true}},
			members:   []string{"store-keys"},
			stored:    fakeKeys{},
			want:      capabilitiesFeatures{Team: true},
		},
		{
			name:      "stored keys beside the ledger",
			manifests: []pluginrt.ManifestInfo{{ID: "ledger", Slots: []string{"observer"}, Builtin: true}, {ID: "store-keys", Slots: []string{"auth"}, Builtin: true}},
			members:   []string{"ledger", "store-keys"},
			events:    ledgerapi.DefaultEventConfig(),
			want:      capabilitiesFeatures{Ledger: true, Events: true, Team: true},
		},
		{
			name:      "other auth plugin enabled",
			manifests: []pluginrt.ManifestInfo{{ID: "token-auth", Slots: []string{"auth"}}},
			members:   []string{"token-auth"},
			want:      capabilitiesFeatures{},
		},
		{
			name:      "other plugin providing the stored key service",
			manifests: []pluginrt.ManifestInfo{{ID: "other-keys", Slots: []string{"auth"}}},
			members:   []string{"other-keys"},
			stored:    ownedKeys{fakeKeys: fakeKeys{}, owner: "other-keys"},
			want:      capabilitiesFeatures{Team: true},
		},
		{
			name:      "stored key service of the wrong form",
			manifests: []pluginrt.ManifestInfo{{ID: "other-keys", Slots: []string{"auth"}}},
			members:   []string{"other-keys"},
			stored:    ownedValue{owner: "other-keys"},
			want:      capabilitiesFeatures{},
		},
		{
			name:      "pricing registered but disabled",
			manifests: []pluginrt.ManifestInfo{{ID: "pricing", Slots: []string{"meter"}, Builtin: true}},
			want:      capabilitiesFeatures{},
		},
		{
			name:      "pricing enabled",
			manifests: []pluginrt.ManifestInfo{{ID: "pricing", Slots: []string{"meter"}, Builtin: true}},
			members:   []string{"pricing"},
			want:      capabilitiesFeatures{Pricing: true},
		},
		{
			name:      "other meter plugin providing the price table",
			manifests: []pluginrt.ManifestInfo{{ID: "own-prices", Slots: []string{"meter"}}},
			members:   []string{"own-prices"},
			provider:  "own-prices",
			service:   &pricingtest.FakeTable{},
			want:      capabilitiesFeatures{Pricing: true},
		},
		{
			name:      "price table of a plugin outside the meter slot",
			manifests: []pluginrt.ManifestInfo{{ID: "own-prices", Slots: []string{"auth"}}},
			members:   []string{"own-prices"},
			provider:  "own-prices",
			service:   &pricingtest.FakeTable{},
			want:      capabilitiesFeatures{},
		},
		{
			name:      "other meter plugin without a price table",
			manifests: []pluginrt.ManifestInfo{{ID: "budget-meter", Slots: []string{"meter"}}},
			members:   []string{"budget-meter"},
			provider:  "budget-meter",
			service:   ownedValue{owner: "budget-meter"},
			want:      capabilitiesFeatures{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, key, _ := gatewayHandler(t, "gateway_capabilities")
			w := standardGateway()
			w.manifests = append(w.manifests, tc.manifests...)
			w.view.members = append(w.view.members, tc.members...)
			if tc.provider != "" {
				w.view.provider = tc.provider
				w.view.service = tc.service
			}
			w.view.stored = tc.stored
			w.events = tc.events
			w.config().apply(h)

			var caps capabilitiesAnswer
			getJSON(t, h, key, "/admin/v1/capabilities", &caps)
			if caps.Features != tc.want {
				t.Fatalf("features = %+v want %+v", caps.Features, tc.want)
			}

			var plugins struct {
				Slots []slotView `json:"slots"`
			}
			getJSON(t, h, key, "/admin/v1/plugins", &plugins)
			var observerEnabledLedger bool
			for _, s := range plugins.Slots {
				if s.Slot != "observer" {
					continue
				}
				for _, p := range s.Plugins {
					if p.Enabled && (p.ID == "ledger" || (tc.provider != "" && p.ID == tc.provider)) {
						observerEnabledLedger = true
					}
				}
			}
			if caps.Features.Ledger != observerEnabledLedger {
				t.Fatalf("capabilities.features.ledger=%t disagrees with plugins observer slot=%t", caps.Features.Ledger, observerEnabledLedger)
			}
		})
	}
}

func TestCapabilitiesRejectsUnauthenticatedAndInvalidRequests(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_capabilities_ledger")

	unauth := request(t, h, "", "GET", "/admin/v1/capabilities", "", nil)
	wantCode(t, unauth, 401, "unauthorized")
	for _, leaked := range []string{"features", "permissions", "ledger", "initialized", "actor"} {
		if strings.Contains(unauth.Body.String(), leaked) {
			t.Fatalf("unauthenticated response leaked %q: %s", leaked, unauth.Body.String())
		}
	}

	wantCode(t, request(t, h, key, "GET", "/admin/v1/capabilities?foo=1", "", nil), 400, "bad_request")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/capabilities", "x", nil), 400, "bad_request")
}

func TestCapabilitiesAcceptsBrowserSessionCookie(t *testing.T) {
	h, _, _ := gatewayHandler(t, "gateway_capabilities_ledger")
	now := stateFixtureNow
	h.now = func() time.Time { return now }
	token, _, err := h.sessions.create(fixtureUser(t, h), now)
	if err != nil {
		t.Fatal(err)
	}
	rec := request(t, h, "", "GET", "/admin/v1/capabilities", "", browser(withCookie(token)))
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got capabilitiesAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Authenticated || !got.Features.Ledger || !got.Features.Events {
		t.Fatalf("unexpected cookie capabilities answer: %+v", got)
	}
}

func TestCapabilitiesCancelledBeforeWriteReleasesView(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_capabilities")
	w := standardGateway()
	ctx, cancel := context.WithCancel(t.Context())
	w.config().apply(h)
	wrapped := h.reads.Gateway
	h.reads.Gateway = func() GatewayView { cancel(); return wrapped() }
	r := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/capabilities", nil)
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
	r.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Body.Len() != 0 {
		t.Fatalf("wrote response after cancel: %s", rec.Body.String())
	}
	if w.view.released != 1 {
		t.Fatalf("view released %d times, want 1", w.view.released)
	}
}
