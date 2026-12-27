package contract_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const shortProto = "fake-short"

var inputOnly = []contract.Measure{{Name: "input_tokens", Unit: contract.UnitToken}}

type shortIngress struct{ kind string }

var _ contract.Ingress = (*shortIngress)(nil)

func (*shortIngress) Protocol() string { return shortProto }

func (in *shortIngress) Receive(_ context.Context, r *http.Request) (contract.Envelope, error) {
	controls, err := contract.ParseControls(r.Header)
	if err != nil {
		return contract.Envelope{}, &contract.Reject{Status: http.StatusBadRequest, Message: "bad control header", Err: err}
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return contract.Envelope{}, fmt.Errorf("read the request body: %w", err)
	}
	return contract.Envelope{
		Kind: in.kind, Keys: callerKeys(r), Header: contract.EnvelopeHeader(r.Header),
		Controls: controls, Body: body,
	}, nil
}

func (*shortIngress) Decode(_ context.Context, _ *contract.Envelope, body []byte) (contract.Decoded, error) {
	var head struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &head); err != nil || head.Model == "" {
		return contract.Decoded{}, &contract.Reject{Status: http.StatusBadRequest, Message: "malformed request", Err: err}
	}
	return contract.Decoded{IR: body, Model: head.Model}, nil
}

func (*shortIngress) Encode(_ context.Context, _ *contract.Call, ir any) ([]byte, error) {
	b, ok := ir.([]byte)
	if !ok {
		return nil, &contract.InternalError{Message: fmt.Sprintf("short ingress got an IR of type %T", ir)}
	}
	return b, nil
}

func (*shortIngress) WriteResult(_ context.Context, w http.ResponseWriter, _ *contract.Call, res *contract.Result) error {
	if res.Protocol != shortProto {
		return &contract.InternalError{Message: "short ingress got a result in protocol " + res.Protocol}
	}
	w.Header().Set("Content-Type", "application/json")
	return write(w, res.Raw)
}

func (*shortIngress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	return writeOutcome(w, o)
}

type shortKind struct {
	badEstimate bool
}

var _ contract.Kind = (*shortKind)(nil)

func (*shortKind) Capabilities() contract.Capabilities { return contract.Capabilities{} }
func (*shortKind) Measures() []contract.Measure        { return inputOnly }

func (*shortKind) Defaults() contract.GovernanceDefaults {
	return contract.GovernanceDefaults{Retries: 2, BackoffBase: 50 * time.Millisecond, Deadline: 3 * time.Second}
}

func (k *shortKind) Estimate(_ context.Context, call *contract.Call) (contract.Usage, error) {
	if k.badEstimate {
		return contract.Usage{"pages": {Value: 1, Source: contract.SourceEstimated}}, nil
	}
	return contract.Usage{"input_tokens": {Value: float64(len(call.Body) / 4), Source: contract.SourceEstimated}}, nil
}

func (*shortKind) Complete(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
	if ans.Result == nil {
		return contract.Answer{}, &contract.InternalError{Message: "short kind got a streamed answer"}
	}
	return ans, nil
}

type shortUpstream struct{ status int }

var _ contract.Upstream = (*shortUpstream)(nil)

func (*shortUpstream) Protocol() string                              { return shortProto }
func (*shortUpstream) Prefill(contract.UpstreamAccount, string) bool { return false }

func (*shortUpstream) ParseAccount(raw json.RawMessage) (any, error) {
	if err := decodeStrict(raw, &struct{}{}); err != nil {
		return nil, err
	}
	return nil, nil
}

func (u *shortUpstream) Send(_ context.Context, call *contract.Call, _ *contract.Attempt, _ contract.UpstreamAccount) (contract.Reply, error) {
	if call.Stream {
		return contract.Reply{}, &contract.InternalError{Message: "short upstream asked for a stream"}
	}
	switch u.status {
	case 0, http.StatusOK:
	case http.StatusTooManyRequests:
		return contract.Reply{}, &contract.Failure{
			Category: contract.Transient, Pushback: true, RetryAfter: 2 * time.Second,
			Status: u.status, Message: "rate limited",
		}
	case http.StatusBadRequest:

		return contract.Reply{}, &contract.Failure{
			Category: contract.RequestRejected, Status: u.status, Message: "questions missing",
			Usage: contract.Usage{"input_tokens": {Value: 9, Source: contract.SourceMeasured}},
		}
	default:
		return contract.Reply{}, fmt.Errorf("upstream answered %d", u.status)
	}
	raw := []byte(`{"answers":[{"p":0.9}],"usage":{"input_tokens":21}}`)
	return contract.Reply{Result: &contract.Result{
		Raw: raw, Protocol: shortProto, Payload: raw,
		Usage: contract.Usage{"input_tokens": {Value: 21, Source: contract.SourceMeasured}},
	}}, nil
}
