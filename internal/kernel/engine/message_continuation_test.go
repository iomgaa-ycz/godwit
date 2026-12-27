package engine

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallMessageUsesRememberedContinuationFailure(t *testing.T) {
	for _, category := range []contract.Category{contract.RequestRejected, contract.ResultInvalid} {
		t.Run(string(category), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prefill := true
				f := newFx(t, continuationFixture, func(f *fx) {
					f.accounts[0].Credential = contract.NewCredential([]byte("fake-continuation-material"))
					f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { return prefill }
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 1 {
							cut := &contract.Failure{Category: category, Status: 400, Message: "original cut fake-continuation-material"}
							return contract.Reply{Stream: f.stream(content("hel"), errEv(cut))}, nil
						}
						prefill = false
						return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "opening failure"}
					}
				})
				f.serve(true)
				rec := endRecord(t, f)
				if len(rec.Call.Attempts) != 2 || rec.Call.Message != "original cut [key redacted]" {
					t.Fatalf("call %+v", rec.Call)
				}
				_, errs, _, _, _ := f.in.written()
				if len(errs) != 1 || errs[0].Message != "original cut fake-continuation-material" {
					t.Fatalf("caller outcomes %+v", errs)
				}
			})
		})
	}
}
