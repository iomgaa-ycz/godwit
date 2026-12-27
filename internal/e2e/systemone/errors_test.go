package systemone_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"
)

func TestErrorBodyPassedThrough(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		errType string
	}{
		{
			name: "422, a list of validation problems", status: http.StatusUnprocessableEntity,
			body: "{ \"detail\" : [ { \"type\":\"model_attributes_type\" ,\n  \"loc\":[\"body\",\"questions\",\"positive\",\"noul\",\"criteria\"],\n" +
				"  \"msg\":\"Input should be a valid dictionary or object to extract fields from\", \"input\":\"is it positive\" } ]\n}\n",
		},
		{
			name: "400, a detail with an error_type", status: http.StatusBadRequest,
			body:    "{\n \"detail\" :{ \"message\": \"Noul question must have criteria or instructions: positive\" , \"error_type\":\"invalid_request_error\" }\n }\n",
			errType: "invalid_request_error",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := replying(t, tc.status, []byte(tc.body))
			w := worldOn(t, u)
			r := w.call(okRequest(t))
			if r.status != tc.status || string(r.body) != tc.body {
				t.Fatalf("status %d, body %q; want %d and the upstream's body %q", r.status, r.body, tc.status, tc.body)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type %q, want application/json", ct)
			}
			outs := w.outs.all()
			if len(outs) != 1 {
				t.Fatalf("%d outcomes written, want 1", len(outs))
			}
			if o := outs[0]; o.Kind != contract.OutcomeRequestRejected || o.Protocol != typesafesystemone.Protocol ||
				!bytes.Equal(o.Raw, []byte(tc.body)) || o.Type != tc.errType {
				t.Fatalf("outcome %+v, want request_rejected in %s with the upstream's body as Raw and type %q", o, typesafesystemone.Protocol, tc.errType)
			}
			w.wantFailures(contract.OutcomeRequestRejected)
		})
	}
}

func TestZeroAccounts(t *testing.T) {
	w := newWorld(t, nil)
	r := w.call(okRequest(t))
	wantError(t, r, http.StatusNotFound, "invalid_request_error")
	var body nativeError
	if err := json.Unmarshal(r.body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Detail.Code != "model_not_found" || r.header.Get("X-Godwit-Outcome") != "refused" {
		t.Fatalf("empty System One: %s %v", r.body, r.header)
	}
	w.wantFailures(contract.OutcomeRefused)
}
