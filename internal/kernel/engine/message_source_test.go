package engine

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallMessageUsesSourceAttemptMaterials(t *testing.T) {
	for _, laterUnsupported := range []bool{false, true} {
		name := "latest attempt"
		if laterUnsupported {
			name = "earlier refusal"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const message = "refusal fake-first-account-material"
				f := newFx(t, withTranslated, func(f *fx) {
					f.accounts = []account.Account{
						{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-first-account-material"))},
					}
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{}, safetyRefusal(message)
					}
					if laterUnsupported {
						f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-last-account-material"))})
						f.translator.reqErr = &contract.Unsupported{Feature: "synthetic-feature"}
					}
				})
				f.serve(false)
				rec := endRecord(t, f)
				wantAttempts := 1
				if laterUnsupported {
					wantAttempts = 2
				}
				if len(rec.Call.Attempts) != wantAttempts || rec.Call.Attempts[0].End != contract.AttemptFailure {
					t.Fatalf("attempts %+v", rec.Call.Attempts)
				}
				if laterUnsupported && rec.Call.Attempts[1].End != contract.AttemptUnsupported {
					t.Fatalf("later attempt %+v", rec.Call.Attempts[1])
				}
				if rec.Call.Message != "refusal [key redacted]" || rec.Call.Attempts[0].Error != "refusal [key redacted]" {
					t.Fatalf("message %q, attempt error %q", rec.Call.Message, rec.Call.Attempts[0].Error)
				}
				if len(f.in.outcomes) != 1 || f.in.outcomes[0].Message != message {
					t.Fatalf("caller outcomes %+v", f.in.outcomes)
				}
			})
		})
	}
}

func TestUnsupportedMessageKeepsFirstSourceAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &contract.Unsupported{Feature: "fake-first-account-material"}
		f := newFx(t, withTranslated, accountsFor("a1", "a2"), func(f *fx) {
			for i := range f.accounts {
				f.accounts[i].Adapter = "up2"
			}
			f.accounts[0].Credential = contract.NewCredential([]byte(first.Feature))
			f.accounts[1].Credential = contract.NewCredential([]byte("fake-last-account-material"))
			calls := 0
			f.transforms = append(f.transforms, &fakeTransform{f: f, id: "try-source", try: func(b []byte) ([]byte, error) {
				calls++
				f.translator.reqErr = first
				if calls > 1 {
					f.translator.reqErr = &contract.Unsupported{Feature: "second-feature"}
				}
				return b, nil
			}})
		})
		f.serve(false)
		rec := endRecord(t, f)
		if len(rec.Call.Attempts) != 2 || rec.Call.Stop != contract.CallStopUnsupported || rec.Call.Message != `target protocol does not support feature "[key redacted]"` {
			t.Fatalf("call %+v", rec.Call)
		}
		if got := f.outcomeWritten().Message; got != first.Error() {
			t.Fatalf("caller message %q, want %q", got, first.Error())
		}
	})
}
