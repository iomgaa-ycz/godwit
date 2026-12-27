package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestParseAccountDecodesStrictly(t *testing.T) {
	t.Parallel()
	up := &streamUpstream{}
	got, err := up.ParseAccount(json.RawMessage(`{"region":"eu"}`))
	if st, ok := got.(*streamSettings); err != nil || !ok || st.Region != "eu" {
		t.Errorf("ParseAccount = %#v, %v; want settings with region eu", got, err)
	}
	if got, err := up.ParseAccount(nil); err != nil || got == nil {
		t.Errorf("ParseAccount(nil) = %#v, %v; want empty settings and no error", got, err)
	}
	for name, raw := range map[string]string{
		"an unknown field":        `{"region":"eu","reigon":"us"}`,
		"data after the settings": `{"region":"eu"} {}`,
		"not an object":           `"eu"`,
	} {
		if _, err := up.ParseAccount(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: ParseAccount accepted %s", name, raw)
		}
	}
	if _, err := up.ParseAccount(json.RawMessage(`{"reigon":"us"}`)); err == nil || !strings.Contains(err.Error(), "reigon") {
		t.Errorf("the error does not name the field: %v", err)
	}

	short := &shortUpstream{}
	if _, err := short.ParseAccount(nil); err != nil {
		t.Errorf("ParseAccount(nil) of an adapter without settings: %v", err)
	}
	if _, err := short.ParseAccount(json.RawMessage(`{"region":"eu"}`)); err == nil {
		t.Error("an adapter without settings accepted some")
	}
}

func TestSendGetsTheParsedSettings(t *testing.T) {
	t.Parallel()
	up := &streamUpstream{}
	parsed, err := up.ParseAccount(json.RawMessage(`{"region":"eu"}`))
	if err != nil {
		t.Fatal(err)
	}
	call := &contract.Call{ID: "c"}
	try := &contract.Attempt{CallID: "c", Seq: 1, Request: contract.AttemptRequest{Body: []byte(`{"model":"m","prompt":"p"}`)}}

	acct := account
	acct.Settings = parsed
	if reply, err := up.Send(t.Context(), call, try, acct); err != nil || reply.Result == nil {
		t.Errorf("Send with parsed settings = %+v, %v", reply, err)
	}

	acct.Settings = json.RawMessage(`{"region":"eu"}`)
	_, err = up.Send(t.Context(), call, try, acct)
	var ie *contract.InternalError
	if !errors.As(err, &ie) {
		t.Errorf("Send with settings of another type = %v, want an *InternalError", err)
	}
}

type quotaUpstream struct {
	streamUpstream
	answeredAt time.Time
	used       float64
}

var _ contract.QuotaQuerier = (*quotaUpstream)(nil)

func (u *quotaUpstream) QueryQuota(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
	return contract.QuotaSignal{
		Windows:    []contract.QuotaWindow{{Name: "5h", Used: u.used, Span: 5 * time.Hour}},
		ObservedAt: u.answeredAt,
		Complete:   true,
	}, nil
}

func (*quotaUpstream) QuotaInterval(contract.UpstreamAccount) time.Duration { return time.Minute }

func TestQuotaQuerierIsOptional(t *testing.T) {
	t.Parallel()
	if _, ok := any(&streamUpstream{}).(contract.QuotaQuerier); ok {
		t.Error("an adapter with no query implements QuotaQuerier")
	}
	var up contract.Upstream = &quotaUpstream{}
	q, ok := up.(contract.QuotaQuerier)
	if !ok {
		t.Fatal("the adapter that can query is not found by a type assertion")
	}
	if d := q.QuotaInterval(account); d <= 0 {
		t.Errorf("QuotaInterval = %v, want a positive wait", d)
	}
}

func TestQuotaQueryIsStampedWhenTheUpstreamAnswered(t *testing.T) {
	t.Parallel()
	started := at
	reported := at.Add(time.Minute)
	answered := at.Add(2 * time.Minute)
	up := &quotaUpstream{answeredAt: answered, used: 40}

	sig, err := up.QueryQuota(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.ValidateQuota(sig); err != nil {
		t.Fatalf("the signal a query gives is not valid: %v", err)
	}
	fromAttempt := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	got, gotAt, err := contract.ApplyQuota(fromAttempt, reported, sig)
	if err != nil || len(got) != 1 || got[0].Used != 40 || !gotAt.Equal(answered) {
		t.Errorf("after the query: %+v at %v, %v; want used 40 at %v", got, gotAt, err, answered)
	}

	stale := sig
	stale.ObservedAt = started
	got, gotAt, err = contract.ApplyQuota(fromAttempt, reported, stale)
	if err != nil || got[0].Used != 10 || !gotAt.Equal(reported) {
		t.Errorf("a signal stamped with the start: %+v at %v, %v; want the attempt's report kept", got, gotAt, err)
	}
}
