package engine

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestSwitchesAreTakenWhenTheCallBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, replyWithHeader(upHeaders()))
		defer f.stop()
		reply := f.ups[0].send
		swapped := false
		f.ups[0].send = func(ctx context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if !swapped {
				swapped = true
				opts := *f.eng.opts.Load()
				opts.ForwardAllHeaders = true
				f.eng.setOptions(opts)
			}
			return reply(ctx, call, try)
		}

		first := f.serve(true)
		if first.Code != http.StatusOK {
			t.Fatalf("first call: status %d", first.Code)
		}
		wantHeaders(t, first.Result().Header, defaultHeaders, "X-Ratelimit-Remaining-Requests", "Set-Cookie")

		second := f.serve(true)
		if second.Code != http.StatusOK {
			t.Fatalf("second call: status %d", second.Code)
		}
		wantHeaders(t, second.Result().Header, allHeaders, "Set-Cookie")
	})
}
