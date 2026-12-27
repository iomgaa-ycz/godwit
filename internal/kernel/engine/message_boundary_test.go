package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallRecordsCredentialBoundary(t *testing.T) {
	for _, punctuation := range []string{"&", ";", ",", "(", "'", " ", `"`, "界"} {
		t.Run(punctuation, func(t *testing.T) {
			value := "synthetic" + punctuation + "remaining-material"
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			for _, form := range []string{value, url.QueryEscape(value), string(encoded[1 : len(encoded)-1])} {
				synctest.Test(t, func(t *testing.T) {
					source := "before " + strings.Repeat(" ", 8173) + form + " after"
					f := newFx(t, func(f *fx) {
						f.accounts[0].Credential = contract.NewCredential([]byte(value))
						f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
							return contract.Reply{}, &contract.Failure{
								Category: contract.RequestRejected, Status: 400, Protocol: protoIn,
								Raw: []byte(source), Message: source, Header: http.Header{"X-Request-Id": {source}},
							}
						}
					})
					f.serve(false)
					rec := endRecord(t, f)
					if len(rec.Call.Attempts) != 1 {
						t.Fatal("missing attempt")
					}
					at := rec.Call.Attempts[0]
					for name, text := range map[string]string{"Error": at.Error, "RequestID": at.RequestID, "Message": rec.Call.Message} {
						if text != "before" {
							t.Errorf("%s retained credential material: %q", name, text)
						}
					}
					if got := f.outcomeWritten().Message; got != source {
						t.Fatal("caller message changed")
					}
				})
			}
		})
	}
}
