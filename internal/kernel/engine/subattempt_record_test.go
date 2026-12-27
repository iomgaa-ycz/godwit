package engine

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type unencodableSubRequest struct{}

func (unencodableSubRequest) MarshalJSON() ([]byte, error) {
	return nil, &contract.InternalError{Message: "synthetic encode failure"}
}

func TestEarlySubAttemptErrorIsRecorded(t *testing.T) {
	for _, setup := range []string{"canceled context", "expired context", "encode error"} {
		for _, mode := range []string{"direct", "wrapped", "new judgment"} {
			for _, previousChild := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/previous_child=%v", setup, mode, previousChild), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						wantError := "sub-attempt asked for with a context that is already done"
						if setup == "encode error" {
							wantError = "sub-attempt"
						}
						if mode == "new judgment" {
							wantError = "synthetic completion failure"
						}
						f := newFx(t, func(f *fx) {
							f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
								if previousChild {
									if _, err := sub.SubAttempt(ctx, reqIR{Model: "m"}); err != nil {
										t.Fatal(err)
									}
								}
								var err error
								switch setup {
								case "encode error":
									_, err = sub.SubAttempt(ctx, unencodableSubRequest{})
								case "expired context":
									child, cancel := context.WithTimeout(ctx, time.Second)
									defer cancel()
									time.Sleep(2 * time.Second)
									_, err = sub.SubAttempt(child, reqIR{Model: "m"})
								default:
									child, cancel := context.WithCancel(ctx)
									cancel()
									_, err = sub.SubAttempt(child, reqIR{Model: "m"})
								}
								if err == nil {
									t.Fatal("expected child setup error")
								}
								switch mode {
								case "wrapped":
									err = fmt.Errorf("child setup: %w", err)
								case "new judgment":
									err = &contract.InternalError{Message: "synthetic completion failure", Err: err}
								}
								return contract.Answer{}, err
							}
						})
						response := f.serve(false)
						rec := endRecord(t, f)
						wantAttempts := 1
						if previousChild {
							wantAttempts++
						}
						if response.Code != http.StatusInternalServerError || rec.Outcome != contract.OutcomeInternal || rec.Call.Stop != contract.CallStopInternal || rec.Seq != wantAttempts || len(rec.Call.Attempts) != wantAttempts {
							t.Fatalf("response=%d record=%+v call=%+v", response.Code, rec, rec.Call)
						}
						for _, at := range rec.Call.Attempts[:wantAttempts-1] {
							if at.End != contract.AttemptSuccess || at.Error != "" {
								t.Fatalf("earlier attempt changed: %+v", at)
							}
						}
						at := rec.Call.Attempts[wantAttempts-1]
						if at.End != contract.AttemptInternal || at.Error != wantError {
							t.Fatalf("completion error missing: %+v, want %q", at, wantError)
						}
					})
				})
			}
		}
	}
}
