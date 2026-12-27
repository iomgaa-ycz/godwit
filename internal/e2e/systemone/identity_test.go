package systemone_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestIdentityAndGatewayReasonHTTP(t *testing.T) {
	for _, expose := range []bool{false, true} {
		t.Run(fmt.Sprint(expose), func(t *testing.T) {
			u := replying(t, 200, okReply(t))
			w := worldOnWith(t, u, options{eng: engine.Options{ExposeAccountHeader: expose}})
			r := w.call(okRequest(t))
			want := ""
			if expose {
				want = "a1"
			}
			if r.status != 200 || r.header.Get("X-Godwit-Account") != want || r.header.Get("X-Godwit-Call-Id") == "" {
				t.Fatal(r.status, r.header)
			}
			for _, private := range []string{callerKey, upKey} {
				if strings.Contains(fmt.Sprint(r.header)+string(r.body)+w.logs.String(), private) {
					t.Fatal("private value exposed")
				}
			}
			early := w.send(req{body: okRequest(t), key: callerKey, header: map[string]string{contract.HeaderDeadline: "invalid"}})
			if early.status != 400 || early.header.Get("X-Godwit-Call-Id") == "" || early.header.Get("X-Godwit-Outcome") != "refused" || early.header.Get("X-Godwit-Policy") != "" {
				t.Fatal(early.status, early.header)
			}
		})
	}
	u := replying(t, 401, []byte(`{"detail":{"message":"bad account"}}`))
	w := worldOn(t, u)
	r := w.call(okRequest(t))
	var value nativeError
	if r.status != 503 || r.header.Get("X-Godwit-Outcome") != "exhausted" || json.Unmarshal(r.body, &value) != nil || value.Detail.Code != "no_sources" || value.Detail.Message != "no account can serve this model now" {
		t.Fatal(r.status, r.header, string(r.body))
	}
	for _, name := range []string{"X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account"} {
		if r.header.Get(name) != "" {
			t.Fatal(r.header)
		}
	}
}
