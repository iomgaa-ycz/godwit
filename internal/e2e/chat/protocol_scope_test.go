package chat_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"
	"github.com/iomgaa-ycz/godwit/plugins/kind/systemone"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)

const systemOneQuestion = `{"model":"` + model + `","state":{"message":"m"},"questions":{"q":{"type":"noul","instructions":"q?"}}}`

func systemOneWorld(t *testing.T, accts ...account.Account) *world {
	t.Helper()
	return newWorld(t, options{accounts: accts, enabled: []string{typesafesystemone.ID, systemone.ID, typesafe.ID}})
}

func (w *world) askSystemOne() reply {
	w.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, w.srv.URL+typesafesystemone.Path, strings.NewReader(systemOneQuestion))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+callerKey)
	res, err := w.srv.Client().Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			w.t.Error(err)
		}
	}()
	return w.readAll(res)
}

func TestSystemOneCallForAModelOnlyChatCanReachIsNotFound(t *testing.T) {
	w := systemOneWorld(t, account1("c1", neverCalled(t, "openai-compat").base(), upKey))
	got := w.askSystemOne()
	if got.status != http.StatusNotFound || gjson.GetBytes(got.body, "detail.code").String() != "model_not_found" {
		t.Fatalf("status %d body %s, want 404 model_not_found", got.status, got.body)
	}
}

func TestPoolNamesTheCallProtocol(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, `{"model":"jev","answers":{"q":{"type":"noul","noul":0.9}},"usage":{"input_tokens":3,"output_tokens":1}}`)
	}))
	t.Cleanup(ts.Close)
	tsAccount := account1("t1", ts.URL+"/v1", upKey)
	tsAccount.Adapter = typesafe.Name
	w := systemOneWorld(t, account1("c1", okUpstream(t).base(), upKey), tsAccount)
	if got := w.askSystemOne(); got.status != http.StatusOK {
		t.Fatalf("SystemOne status %d body %s", got.status, got.body)
	}
	if got := w.callHeaders(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`, map[string]string{"Authorization": "Bearer " + callerKey}); got.status != http.StatusOK {
		t.Fatalf("Chat status %d body %s", got.status, got.body)
	}
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	var pools []string
	for _, c := range w.m.calls {
		pools = append(pools, c.Pool)
	}
	if strings.Join(pools, ",") != "protocol/typesafe-systemone,protocol/openai-chat" {
		t.Fatalf("pools %q", pools)
	}
}
