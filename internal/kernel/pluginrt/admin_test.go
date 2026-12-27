package pluginrt

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestHostAdminPrefixReservedEvenIfRegistrationErrorIgnored(t *testing.T) {
	for _, path := range []string{"/admin", "/admin/", "/admin/v1/accounts"} {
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
