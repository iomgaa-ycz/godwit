package systemone

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	measuredReq  = `{"model":"jev-latest","state":{"message":"今天天气很好，我很开心"},"questions":{"positive":{"type":"noul","instructions":"Does ` + "`message`" + ` express a positive mood?"}}}`
	measuredResp = `{"model":"jev-1.14.0","answers":{"positive":{"type":"noul","noul":0.98}},"usage":{"input_tokens":292,"output_tokens":20}}`
)

const allReq = `{"model":"jev-latest","state":{"m":"x"},"questions":{
	"category":{"type":"choice","instructions":"which","criteria":{"success":"ok","failure":"not ok"}},
	"satisfaction":{"type":"score","instructions":"how much","criteria":["low","mid","high"]},
	"approved":{"type":"noul","instructions":"approve?"},
	"hand":{"type":"box","instructions":"the hand in ` + "`camera`" + `"}}}`

const (
	choiceAns = `{"type":"choice","choice":"success","probabilities":{"success":0.9,"failure":0.1},"confidence":0.8}`
	scoreAns  = `{"type":"score","score":2,"confidence":0.7}`
	noulAns   = `{"type":"noul","noul":0.95}`
	boxAns    = `{"type":"box","box":{"top":0.25,"bottom":0.82,"left":0.44,"right":0.84},"confidence":0.92}`
)

func answers(parts ...string) string {
	s := `{"model":"jev-1.14.0","answers":{`
	for i, p := range parts {
		if i > 0 {
			s += ","
		}
		s += p
	}
	return s + `},"usage":{"input_tokens":120,"output_tokens":2}}`
}

func one(q string) string { return `{"model":"jev-latest","state":"s","questions":{"q":` + q + `}}` }

const pass contract.Category = ""

func TestComplete(t *testing.T) {
	for _, tc := range []struct {
		name, req, resp string
		want            contract.Category
		msg             string
	}{
		{"measured answer without confidence", measuredReq, measuredResp, pass, ""},
		{"four types with values", allReq, answers(`"category":`+choiceAns, `"satisfaction":`+scoreAns, `"approved":`+noulAns, `"hand":`+boxAns), pass, ""},
		{"noul 0", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":0}`), pass, ""},
		{"noul 1", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":1}`), pass, ""},

		{
			"one question unanswered", allReq,
			answers(`"category":`+choiceAns, `"satisfaction":`+scoreAns, `"hand":`+boxAns),
			contract.ResultInvalid, `typesafe returned no answer for question "approved"`,
		},
		{
			"answer type differs", one(`{"type":"noul"}`), answers(`"q":` + scoreAns),
			contract.ResultInvalid, `typesafe answered question "q" as "score"; expected "noul"`,
		},
		{
			"noul without value", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","confidence":0.5}`),
			contract.ResultInvalid, `typesafe noul answer for question "q" carries no value`,
		},
		{
			"noul null", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":null}`),
			contract.ResultInvalid, `typesafe noul answer for question "q" carries no value`,
		},
		{
			"choice without value", one(`{"type":"choice"}`), answers(`"q":{"type":"choice","confidence":0.8}`),
			contract.ResultInvalid, `typesafe choice answer for question "q" carries no value`,
		},
		{
			"score without value", one(`{"type":"score"}`), answers(`"q":{"type":"score","confidence":0.7}`),
			contract.ResultInvalid, `typesafe score answer for question "q" carries no value`,
		},
		{
			"box without value", one(`{"type":"box"}`), answers(`"q":{"type":"box","confidence":0.92}`),
			contract.ResultInvalid, `typesafe box answer for question "q" carries no box`,
		},
		{
			"noul -0.1", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":-0.1}`),
			contract.ResultInvalid, `typesafe noul answer for question "q" is outside [0,1]: -0.1`,
		},
		{
			"noul 1.5", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":1.5}`),
			contract.ResultInvalid, `typesafe noul answer for question "q" is outside [0,1]: 1.5`,
		},

		{"kind instead of type, passes", one(`{"kind":"noul"}`), answers(`"q":` + noulAns), pass, ""},
		{
			"kind instead of type, checked", one(`{"kind":"noul"}`), answers(`"q":` + scoreAns),
			contract.ResultInvalid, `typesafe answered question "q" as "score"; expected "noul"`,
		},
		{"unknown type, same type, no value", one(`{"type":"rank"}`), answers(`"q":{"type":"rank"}`), pass, ""},
		{
			"unknown type, other type", one(`{"type":"rank"}`), answers(`"q":` + noulAns),
			contract.ResultInvalid, `typesafe answered question "q" as "noul"; expected "rank"`,
		},
		{
			"noul as a string", one(`{"type":"noul"}`), answers(`"q":{"type":"noul","noul":"0.9"}`),
			contract.ResultInvalid, `typesafe noul answer for question "q" carries no value`,
		},
		{"extra answer nobody asked", one(`{"type":"noul"}`), answers(`"q":`+noulAns, `"other":`+scoreAns), pass, ""},
		{"no questions in the request", `{"model":"jev-latest","state":"s"}`, answers(), pass, ""},
		{"questions not an object", `{"model":"jev-latest","state":"s","questions":[1]}`, answers(), pass, ""},
		{
			"body order decides the message",
			`{"questions":{"z":{"type":"noul"},"a":{"type":"noul"}}}`, answers(),
			contract.ResultInvalid, `typesafe returned no answer for question "z"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.resp)
			keep := bytes.Clone(raw)
			res := &contract.Result{Raw: raw, Payload: raw, Protocol: "typesafe-systemone"}
			ans := contract.Answer{Result: res}
			call := &contract.Call{Body: []byte(tc.req), IR: []byte(tc.req)}
			got, err := kind{}.Complete(context.Background(), call, ans, nil)
			if tc.want == pass {
				if err != nil {
					t.Fatalf("Complete = %v, want pass", err)
				}
			} else {
				var f *contract.Failure
				if !errors.As(err, &f) {
					t.Fatalf("Complete = %v, want a %s failure", err, tc.want)
				}
				if f.Category != tc.want {
					t.Fatalf("Complete = %v, want category %s", f, tc.want)
				}
				if verr := f.Validate(); verr != nil {
					t.Fatalf("failure does not validate: %v", verr)
				}
				if f.Status != 0 {
					t.Errorf("failure status = %d, want unset", f.Status)
				}
				if f.Message != tc.msg {
					t.Errorf("message = %q, want %q", f.Message, tc.msg)
				}
			}
			if got.Result != res || got.Events != nil {
				t.Error("Complete did not return the answer it was given")
			}
			if !bytes.Equal(res.Raw, keep) {
				t.Error("Complete changed Result.Raw")
			}
		})
	}
}

func TestCompleteShape(t *testing.T) {
	body := []byte(measuredReq)
	good := []byte(measuredResp)
	deep := bytes.Repeat([]byte("["), 7<<20)
	balanced := append(bytes.Repeat([]byte("["), 10001), bytes.Repeat([]byte("]"), 10001)...)
	for _, tc := range []struct {
		name string
		call *contract.Call
		ans  contract.Answer
	}{
		{"events", &contract.Call{IR: body}, contract.Answer{Events: []contract.Event{{Class: contract.EventEnd}}}},
		{"no result", &contract.Call{IR: body}, contract.Answer{}},
		{"payload not bytes", &contract.Call{IR: body}, contract.Answer{Result: &contract.Result{Raw: good, Payload: string(good)}}},
		{"IR not bytes", &contract.Call{IR: string(body)}, contract.Answer{Result: &contract.Result{Raw: good, Payload: good}}},
		{"payload not JSON", &contract.Call{IR: body}, contract.Answer{Result: &contract.Result{Raw: good[:10], Payload: good[:10]}}},
		{"IR nested millions deep", &contract.Call{IR: deep}, contract.Answer{Result: &contract.Result{Raw: good, Payload: good}}},
		{"payload nested millions deep", &contract.Call{IR: body}, contract.Answer{Result: &contract.Result{Raw: deep, Payload: deep}}},
		{"IR balanced past the nesting limit", &contract.Call{IR: balanced}, contract.Answer{Result: &contract.Result{Raw: good, Payload: good}}},
		{"payload balanced past the nesting limit", &contract.Call{IR: body}, contract.Answer{Result: &contract.Result{Raw: balanced, Payload: balanced}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := kind{}.Complete(context.Background(), tc.call, tc.ans, nil)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("Complete = %v, want an internal error", err)
			}
		})
	}
}
