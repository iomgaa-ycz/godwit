package openaichat

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func askedCall() *contract.Call {
	return &contract.Call{ID: "1", Model: "asked", Stream: true, IR: &chat.Request{Model: "asked", Stream: true}}
}

func TestEncodedReplyKeepsTheUpstreamsModel(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, tc := range []struct{ upstream, want string }{{"up-name", "up-name"}, {"", "asked"}} {
		t.Run(tc.want, func(t *testing.T) {
			w := writeEvents(t, in, askedCall(),
				contract.Event{Class: contract.EventMetadata, Payload: chat.Event{Kind: chat.KStart, MsgID: "abc", Model: tc.upstream}},
				contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "hi"}},
				contract.Event{Class: contract.EventEnd, Payload: chat.Event{Kind: chat.KStop, Stop: "stop"}},
			)
			cs := chunks(t, datas(t, w.Body.String()))
			if len(cs) != 4 {
				t.Fatalf("%d frames", len(cs))
			}
			for i, c := range cs[:3] {
				if c.Model != tc.want {
					t.Errorf("chunk %d names %q, want %q", i, c.Model, tc.want)
				}
			}
			res := chat.Result{ID: "r1", Model: tc.upstream, Parts: []chat.Part{{Kind: chat.Text, Text: "a"}}, Stop: "stop"}
			rec := httptest.NewRecorder()
			if err := in.WriteResult(context.Background(), rec, askedCall(), &contract.Result{Payload: res}); err != nil {
				t.Fatal(err)
			}
			var got struct {
				Model string `json:"model"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Model != tc.want {
				t.Errorf("body %s (%v), want model %q", rec.Body.String(), err, tc.want)
			}
		})
	}
}

type reply struct{ name, upstream, want string }

var replies = []reply{
	{
		"another name is preserved", `{"id":"c1",  "object":"chat.completion.chunk","created":1,"model":"up-name" ,"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		`{"id":"c1",  "object":"chat.completion.chunk","created":1,"model":"up-name" ,"choices":[{"index":0,"delta":{"content":"hi"}}]}`,
	},
	{"the same name is left as it is", `{"id":"c1", "model" : "asked","choices":[]}`, `{"id":"c1", "model" : "asked","choices":[]}`},
	{"no model is left as it is", `{"id":"c1","choices":[],"usage":{"prompt_tokens":1}}`, `{"id":"c1","choices":[],"usage":{"prompt_tokens":1}}`},
	{"a model that is not a string is left", `{"id":"c1","model":null}`, `{"id":"c1","model":null}`},
	{"a model deeper down is left", `{"choices":[{"delta":{"model":"up-name"}}]}`, `{"choices":[{"delta":{"model":"up-name"}}]}`},
}

func TestPassedThroughFramesKeepTheUpstreamsModel(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, c := range append(slices.Clone(replies), reply{"the end marker", `[DONE]`, `[DONE]`}) {
		t.Run(c.name, func(t *testing.T) {
			w := writeEvents(t, in, askedCall(), contract.Event{Class: contract.EventContent, Raw: []byte(c.upstream), Protocol: Protocol})
			if got := w.Body.String(); got != "data: "+c.want+"\n\n" {
				t.Errorf("wrote %q, want %q", got, "data: "+c.want+"\n\n")
			}
		})
	}

	raw := []byte(replies[0].upstream)
	writeEvents(t, in, askedCall(), contract.Event{Class: contract.EventContent, Raw: raw, Protocol: Protocol})
	if string(raw) != replies[0].upstream {
		t.Errorf("the event's frame was changed to %q", raw)
	}
}

func TestPassedThroughResultKeepsTheUpstreamsModel(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, c := range replies {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := in.WriteResult(context.Background(), w, askedCall(), &contract.Result{Raw: []byte(c.upstream), Protocol: Protocol}); err != nil {
				t.Fatal(err)
			}
			if w.Body.String() != c.want {
				t.Errorf("wrote %q, want %q", w.Body.String(), c.want)
			}
		})
	}
	w := httptest.NewRecorder()
	if err := in.WriteResult(context.Background(), w, nil, &contract.Result{Raw: []byte(replies[0].upstream), Protocol: Protocol}); err != nil {
		t.Fatal(err)
	}
	if w.Body.String() != replies[0].upstream {
		t.Errorf("with no call, wrote %q", w.Body.String())
	}
}

func TestErrorBodiesKeepTheUpstreamsModel(t *testing.T) {
	const upstream = `{"error":{"message":"slow down","type":"rate_limit_error"},"model":"up-name"}`
	o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "slow down", Raw: []byte(upstream), Protocol: Protocol}
	in := newIngress(bodyLimit)

	w := httptest.NewRecorder()
	if err := in.WriteOutcome(context.Background(), w, o); err != nil {
		t.Fatal(err)
	}
	if w.Code != 429 || w.Body.String() != upstream {
		t.Errorf("WriteOutcome wrote %d %q", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	sw := openStream(t, in, w, askedCall())
	if err := sw.Fail(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if got := w.Body.String(); got != "data: "+upstream+"\n\n" {
		t.Errorf("Fail wrote %q", got)
	}
}
