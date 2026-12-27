package engine

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

var slotProbes = map[string]string{
	"ingress":    "ingress.Receive",
	"kind":       "kind.Defaults",
	"auth":       "auth.Authenticate",
	"transform":  "tx.RewriteRequest",
	"cache":      "cache.Lookup",
	"meter":      "meter.Reserve",
	"strategy":   "pick.Order",
	"upstream":   "up2.Protocol",
	"translator": "tr.Request",
}

func TestPathSlotsAreFirstCalledInTheDeclaredOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, withCache(nil), withMeter("meter"), withStrategies("pick"), withModels(map[string]ModelPolicy{"m": {Strategy: "pick"}}), func(f *fx) {
			f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
			f.transforms = []*fakeTransform{{f: f, id: "tx", req: func(b []byte) ([]byte, error) { return b, nil }}}
		})
		defer f.stop()
		before := len(f.j.all())
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		calls := f.j.all()[before:]

		var wantOrder []string
		first := map[string]int{}
		for _, s := range pluginrt.SlotTable() {
			if !s.OnPath {
				continue
			}
			probe, ok := slotProbes[s.Name]
			if !ok {
				t.Fatalf("no probe for the path slot %s", s.Name)
			}
			i := slices.Index(calls, probe)
			if i < 0 {
				t.Fatalf("the call never reached %s (slot %s); journal %v", probe, s.Name, calls)
			}
			first[probe] = i
			wantOrder = append(wantOrder, probe)
		}
		gotOrder := slices.Clone(wantOrder)
		slices.SortFunc(gotOrder, func(a, b string) int { return first[a] - first[b] })
		if !slices.Equal(gotOrder, wantOrder) {
			t.Errorf("first calls in the order %v, the slot table says %v", gotOrder, wantOrder)
		}
	})
}
