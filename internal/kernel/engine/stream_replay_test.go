package engine

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStreamReplayCallerGoneBeforeFirstWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gap := &gapCtx{Context: context.Background()}
		f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}), func(f *fx) {
			f.cacheKind().onReplay = func() { gap.arm(0) }
		})
		defer f.stop()
		f.serveReq(f.req(body("m", true)).WithContext(gap))
		settled, hits := f.cacheHit()
		if len(settled) != 0 || len(hits) != 0 || f.j.count("ingress.OpenStream") != 0 {
			t.Fatalf("caller gone before first write: settlements=%+v hits=%d opens=%d", settled, len(hits), f.j.count("ingress.OpenStream"))
		}
		f.wantOutcome(contract.OutcomeCanceled, 499)
	})
}
