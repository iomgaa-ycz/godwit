package pluginrt

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestHostModelListPathReservedEvenIfRegistrationErrorIgnored(t *testing.T) {
	for _, path := range []string{"/v1/models", "/v1/models/", "/v1/models/gpt-4o"} {
		for _, slot := range []string{"api", "ingress"} {
			t.Run(slot+path, func(t *testing.T) {
				m := contract.Manifest{ID: "reserved", Slots: []string{"ingress", "api"}, Apply: func(c contract.Ctx) error {
					route := contract.Route{Method: http.MethodGet, Path: path}
					var err error
					if slot == "api" {
						_, err = c.Registry().API(route, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
					} else {
						_, err = c.Registry().Ingress(route, &fakeIngress{})
					}
					if err == nil {
						t.Error("reserved registration accepted")
					}
					return nil
				}}
				rt := newRT(t, m)
				reconcile(t, rt, ent("reserved", "{}"))
				if err := rt.CheckActive([]Entry{ent("reserved", "{}")}); err == nil {
					t.Fatal("ignored registration error did not reject collection")
				}
			})
		}
	}
}

func TestHostModelListReservationLeavesNeighbouringPathsAlone(t *testing.T) {
	for _, path := range []string{"/v1/modelsx", "/v1/chat/completions", "/v1/model", "/models"} {
		t.Run(path, func(t *testing.T) {
			m := contract.Manifest{ID: "free", Slots: []string{"api"}, Apply: func(c contract.Ctx) error {
				route := contract.Route{Method: http.MethodGet, Path: path}
				if _, err := c.Registry().API(route, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})); err != nil {
					t.Errorf("registration of %s refused: %v", path, err)
				}
				return nil
			}}
			rt := newRT(t, m)
			reconcile(t, rt, ent("free", "{}"))
			if err := rt.CheckActive([]Entry{ent("free", "{}")}); err != nil {
				t.Fatalf("a path that is not reserved was rejected: %v", err)
			}
		})
	}
}
