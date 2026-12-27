package chat_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type unavailableDefaultTransport struct{}

func (unavailableDefaultTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("replacement must not handle a routed request")
}

func TestReplacedDefaultTransportKeepsAccountUsable(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	var typedNil *http.Transport
	for _, tc := range []struct {
		name      string
		transport http.RoundTripper
	}{{"custom", unavailableDefaultTransport{}}, {"nil", nil}, {"typed-nil", typedNil}} {
		t.Run(tc.name, func(t *testing.T) {
			sample := readSample(t, "glm_nonstream.json")
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusOK, string(sample))
			})
			a := account1("a1", "http://upstream-only.invalid/v1", upKey)
			a.Proxy = u.srv.URL
			http.DefaultTransport = tc.transport
			w := newWorld(t, options{accounts: []account.Account{a}})
			http.DefaultTransport = original
			for range 6 {
				if got := w.call(request(false, "")); got.status != http.StatusOK || string(got.body) != string(sample) {
					t.Fatal("default transport replacement made a healthy account unavailable")
				}
			}
			attempts := 0
			for _, rec := range w.records() {
				if rec.Kind == contract.RecordAttempt {
					attempts++
					if rec.AccountID != "a1" || rec.Category != "" || rec.Status != 0 {
						t.Fatal("transport replacement produced an account failure classification")
					}
				}
			}
			if attempts != 6 || w.count(engine.SlotEngine, "", breaker.EventOpened) != 0 || len(w.acct.Snapshot(time.Now()).Cooldowns) != 0 {
				t.Fatal("transport replacement changed account admission or breaker state")
			}
			w.wantFailures()
		})
	}
}
