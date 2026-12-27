package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func TestSubAttemptErrorKeepsAccountAndJudge(t *testing.T) {
	for _, mode := range []string{"direct", "wrapped", "new judgment"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: time.Second}, admission.Limits{}), func(f *fx) {
					f.accounts[0].Credential = contract.NewCredential([]byte("fake-parent-only"))
					f.accounts[1].Credential = contract.NewCredential([]byte("fake-child-only"))
					f.ups[0].send = func(_ context.Context, _ *contract.Call, attempt *contract.Attempt) (contract.Reply, error) {
						if !attempt.Sub {
							return contract.Reply{Result: defaultResult()}, nil
						}
						if attempt.Target.AccountID != "a2" {
							t.Errorf("child used %s", attempt.Target.AccountID)
						}
						return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 400, Protocol: protoIn, Raw: []byte(`{"error":"bad fake-child-only"}`), Message: "bad fake-child-only"}
					}
					f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
						_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
						switch mode {
						case "wrapped":
							return contract.Answer{}, fmt.Errorf("sub-attempt: %w", err)
						case "new judgment":
							return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid, Message: "judged fake-child-only", Err: err}
						default:
							return contract.Answer{}, err //nolint:wrapcheck
						}
					}
				})
				f.serve(false)
				rec := endRecord(t, f)
				if len(rec.Call.Attempts) != 2 {
					t.Fatalf("attempts %+v", rec.Call.Attempts)
				}
				parent, child := rec.Call.Attempts[0], rec.Call.Attempts[1]
				if parent.Account != "a1" || parent.End != contract.AttemptSuccess || parent.Error != "" || parent.Judge != "" || parent.Status != 0 || parent.Category != "" || parent.Next != contract.NextSubAttempt {
					t.Fatalf("parent %+v", parent)
				}
				judge := "up-up"
				if mode == "new judgment" {
					judge = "kind"
				}
				if child.Account != "a2" || child.End != contract.AttemptFailure || child.Judge != judge || child.Error == "" || !strings.Contains(child.Error, "redacted") {
					t.Fatalf("child %+v", child)
				}
				bytes, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				for _, material := range []string{"fake-parent-only", "fake-child-only"} {
					if strings.Contains(string(bytes), material) {
						t.Fatalf("record leaked %s", material)
					}
				}
				if !strings.Contains(rec.Call.Message, "redacted") {
					t.Fatalf("message %q", rec.Call.Message)
				}
			})
		})
	}
}

func TestSubAttemptInternalErrorKeepsSourceIdentity(t *testing.T) {
	for _, mode := range []string{"direct", "wrapped", "new judgment"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.ups[0].send = func(_ context.Context, _ *contract.Call, attempt *contract.Attempt) (contract.Reply, error) {
						if attempt.Sub {
							return contract.Reply{}, &contract.InternalError{Message: "child transport broken"}
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
					f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
						_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
						switch mode {
						case "wrapped":
							return contract.Answer{}, fmt.Errorf("sub-attempt: %w", err)
						case "new judgment":
							return contract.Answer{}, &contract.InternalError{Message: "kind postprocessing broken", Err: err}
						default:
							return contract.Answer{}, err //nolint:wrapcheck
						}
					}
				})
				f.serve(false)
				rec := endRecord(t, f)
				if len(rec.Call.Attempts) != 2 || rec.Call.Attempts[0].End != contract.AttemptSuccess || rec.Call.Attempts[0].Error != "" {
					t.Fatalf("attempts %+v", rec.Call.Attempts)
				}
				child := rec.Call.Attempts[1]
				message := "child transport broken"
				if mode == "new judgment" {
					message = "kind postprocessing broken"
				}
				if child.End != contract.AttemptInternal || child.Error != message || child.Judge != "" {
					t.Fatalf("internal source %+v", child)
				}
			})
		})
	}
}

func TestPreRedactedURLDelimiterIsHiddenInEveryRecordField(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		proxy, err := url.Parse("http://%2F:fake-password@proxy.invalid:8123")
		if err != nil {
			t.Fatal(err)
		}
		forms := redact.Forms(nil, []*url.URL{proxy}, true)
		source := "https://upstream.invalid/private?token=private-value"
		message := redact.Replace(source, forms)
		raw := redact.Replace(`{"error":"`+source+`"}`, forms)
		f := newFx(t, func(f *fx) {
			f.accounts[0].Proxy = proxy.String()
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 400, Protocol: protoIn, Message: message, Raw: []byte(raw), Header: http.Header{"X-Request-Id": {message}}}
			}
		})
		f.serve(false)
		record := endRecord(t, f)
		if len(record.Call.Attempts) != 1 {
			t.Fatal("missing attempt")
		}
		attempt := record.Call.Attempts[0]
		for _, field := range []string{attempt.Error, attempt.RequestID, record.Call.Message} {
			if !strings.Contains(field, "redacted") {
				t.Fatalf("missing mask: %q", field)
			}
			for _, private := range []string{"upstream.invalid", "private", "private-value"} {
				if strings.Contains(field, private) {
					t.Fatalf("field retained %q: %q", private, field)
				}
			}
		}
	})
}
