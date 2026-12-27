package engine

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const upBody = `{"error":"up says no"}`

func errBody(cat contract.Category, status int, proto string) *contract.Failure {
	return &contract.Failure{
		Category: cat, Status: status, Message: "up says no",
		Raw: []byte(upBody), Protocol: proto, Type: "t-type", Code: "t-code", Param: "t-param",
	}
}

func outcomeOfFailure(k contract.OutcomeKind, f *contract.Failure) contract.Outcome {
	o := contract.Outcome{Kind: k, Message: f.Message, Raw: f.Raw, Protocol: f.Protocol, Type: f.Type, Code: f.Code, Param: f.Param}
	if k == contract.OutcomeRequestRejected {
		o.Status = f.Status
	}
	return o
}

func sendErrFrom(i int, err error) func(*fx) {
	return func(f *fx) {
		f.ups[i].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			return contract.Reply{}, err
		}
	}
}

func completeWith(err error) func(*fx) {
	return func(f *fx) {
		f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
			return contract.Answer{}, err
		}
	}
}

func TestRejectedAndInvalidOutcomesCarryTheUpstreamsError(t *testing.T) {
	rejected := errBody(contract.RequestRejected, http.StatusUnprocessableEntity, protoIn)
	invalid := errBody(contract.ResultInvalid, 0, protoIn)
	crossRejected := errBody(contract.RequestRejected, http.StatusUnprocessableEntity, protoUp)
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		stream bool
		fail   *contract.Failure
		kind   contract.OutcomeKind
		status int
		body   string
	}{
		{"rejected, from Send", sendErr(rejected), false, rejected, contract.OutcomeRequestRejected, 422, upBody},
		{
			"rejected, from the first event of a stream",
			sendStream(nil, errEv(rejected)), true, rejected, contract.OutcomeRequestRejected, 422, upBody,
		},
		{"invalid, from Send", sendErr(invalid), false, invalid, contract.OutcomeResultInvalid, 422, upBody},
		{"invalid, from Complete", completeWith(invalid), false, invalid, contract.OutcomeResultInvalid, 422, upBody},
		{
			"rejected, across protocols",
			func(f *fx) {
				withTranslated(f)
				sendErrFrom(1, crossRejected)(f)
			},
			false, crossRejected, contract.OutcomeRequestRejected, 422, "rebuilt:t-type/t-code/t-param/up says no",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mod)
				defer f.stop()
				rec := f.serve(tc.stream)
				outcomes, streamErrs, _, _, _ := f.in.written()
				want := outcomeOfFailure(tc.kind, tc.fail)
				if len(outcomes) != 1 || len(streamErrs) != 0 || !reflect.DeepEqual(outcomes[0], want) {
					t.Fatalf("outcomes %+v, stream errors %+v; want %+v", outcomes, streamErrs, want)
				}
				if rec.Code != tc.status || rec.Body.String() != tc.body {
					t.Fatalf("the caller got %d %q, want %d %q", rec.Code, rec.Body.String(), tc.status, tc.body)
				}
				if tc.fail.Protocol == protoUp && outcomes[0].Protocol == protoIn {
					t.Fatalf("the outcome's protocol was changed to the ingress's: %+v", outcomes[0])
				}
			})
		})
	}

	t.Run("rejected, inside a stream", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, sendStream(nil, content("a"), errEv(rejected)))
			defer f.stop()
			f.serve(true)
			outcomes, streamErrs, _, _, _ := f.in.written()
			want := outcomeOfFailure(contract.OutcomeRequestRejected, rejected)
			if len(outcomes) != 0 || len(streamErrs) != 1 || !reflect.DeepEqual(streamErrs[0], want) {
				t.Fatalf("outcomes %+v, stream errors %+v; want one stream error %+v", outcomes, streamErrs, want)
			}
		})
	})
}

func TestOtherOutcomesCarryNoUpstreamError(t *testing.T) {
	blockUntilDone := func(f *fx) {
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			<-ctx.Done()
			return contract.Reply{}, fmt.Errorf("stopped: %w", ctx.Err())
		}
	}
	for _, tc := range []struct {
		name     string
		mod      func(*fx)
		deadline string
		want     contract.Outcome
	}{
		{"transient", sendErr(errBody(contract.Transient, 500, protoIn)), "", contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}},
		{"source dead", sendErr(errBody(contract.SourceDead, 401, protoIn)), "", contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}},
		{"transient from Complete", completeWith(errBody(contract.Transient, 0, protoIn)), "", contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}},
		{"internal", completeWith(&contract.InternalError{Message: "kind broke"}), "", contract.Outcome{Kind: contract.OutcomeInternal}},
		{"deadline", blockUntilDone, "1", contract.Outcome{Kind: contract.OutcomeDeadline}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, tc.mod)
				defer f.stop()
				r := f.req(body("m", false))
				if tc.deadline != "" {
					r.Header.Set(contract.HeaderDeadline, tc.deadline)
				}
				rec := f.serveReq(r)
				outcomes, _, _, _, _ := f.in.written()

				if len(outcomes) != 1 {
					t.Fatalf("outcomes %+v", outcomes)
				}
				got := outcomes[0]
				got.RetryAfter = 0
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("outcome %+v, want %+v", outcomes[0], tc.want)
				}
				if rec.Body.String() == upBody {
					t.Fatalf("the upstream's error body went to the caller: %q", rec.Body.String())
				}
			})
		})
	}
}

func TestDirectKeyRefusalNeverGoesOutWithASuccessStatus(t *testing.T) {
	for _, tc := range []struct {
		status, want int
	}{
		{0, http.StatusBadRequest},
		{http.StatusOK, http.StatusBadRequest},
		{http.StatusFound, http.StatusBadRequest},
		{399, http.StatusBadRequest},
		{600, http.StatusBadRequest},
		{-1, http.StatusBadRequest},
		{400, 400},
		{http.StatusUnauthorized, http.StatusUnauthorized},
		{599, 599},
	} {
		t.Run(fmt.Sprintf("failure status %d", tc.status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withDirect, sendErr(rejectedFailure(tc.status)))
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))
				if rec.Code != tc.want {
					t.Fatalf("the caller got %d, want %d", rec.Code, tc.want)
				}
				outcomes, _, _, _, _ := f.in.written()
				if len(outcomes) != 1 || outcomes[0].Kind != contract.OutcomeRequestRejected || outcomes[0].StatusCode() != tc.want {
					t.Fatalf("outcomes %+v", outcomes)
				}

				if outcomes[0].Protocol != protoA || string(outcomes[0].Raw) != `{"error":"key refused"}` {
					t.Fatalf("the error body was lost: %+v", outcomes[0])
				}
			})
		})
	}
}
