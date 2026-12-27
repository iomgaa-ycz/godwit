package systemone

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	typeNoul   = "noul"
	typeChoice = "choice"
	typeScore  = "score"
	typeBox    = "box"
)

func (kind) Complete(_ context.Context, call *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
	req, resp, err := shape(call, ans)
	if err != nil {
		return ans, err
	}
	if msg := check(req, resp); msg != "" {
		return ans, &contract.Failure{Category: contract.ResultInvalid, Message: msg}
	}
	return ans, nil
}

func shape(call *contract.Call, ans contract.Answer) (req, resp []byte, err error) {
	if ans.Result == nil || ans.Events != nil {
		return nil, nil, &contract.InternalError{Message: "systemone: answer is not one non-streamed result"}
	}
	resp, ok := ans.Result.Payload.([]byte)
	if !ok {
		return nil, nil, &contract.InternalError{
			Message: fmt.Sprintf("systemone: result payload is %T, not []byte", ans.Result.Payload),
		}
	}
	req, ok = call.IR.([]byte)
	if !ok {
		return nil, nil, &contract.InternalError{Message: fmt.Sprintf("systemone: call IR is %T, not []byte", call.IR)}
	}
	if !json.Valid(req) {
		return nil, nil, &contract.InternalError{Message: "systemone: call IR is not valid JSON"}
	}
	if !json.Valid(resp) {
		return nil, nil, &contract.InternalError{Message: "systemone: result payload is not valid JSON"}
	}
	return req, resp, nil
}

func check(req, resp []byte) string {
	questions := gjson.GetBytes(req, "questions")
	if !questions.IsObject() {
		return ""
	}

	answers := map[string]gjson.Result{}
	gjson.GetBytes(resp, "answers").ForEach(func(k, v gjson.Result) bool {
		answers[k.String()] = v
		return true
	})
	msg := ""
	questions.ForEach(func(k, q gjson.Result) bool {
		msg = checkOne(k.String(), questionType(q), answers)
		return msg == ""
	})
	return msg
}

func checkOne(name, expected string, answers map[string]gjson.Result) string {
	native, ok := answers[name]
	if !ok {
		return fmt.Sprintf("typesafe returned no answer for question %q", name)
	}
	if got := str(native.Get("type")); got != expected {
		return fmt.Sprintf("typesafe answered question %q as %q; expected %q", name, got, expected)
	}
	switch expected {
	case typeNoul:
		v := native.Get(typeNoul)
		if v.Type != gjson.Number {
			return fmt.Sprintf("typesafe noul answer for question %q carries no value", name)
		}
		if v.Num < 0 || v.Num > 1 {
			return fmt.Sprintf("typesafe noul answer for question %q is outside [0,1]: %v", name, v.Num)
		}
	case typeChoice:
		if native.Get(typeChoice).Type != gjson.String {
			return fmt.Sprintf("typesafe choice answer for question %q carries no value", name)
		}
	case typeScore:
		if native.Get(typeScore).Type != gjson.Number {
			return fmt.Sprintf("typesafe score answer for question %q carries no value", name)
		}
	case typeBox:
		if !native.Get(typeBox).IsObject() {
			return fmt.Sprintf("typesafe box answer for question %q carries no box", name)
		}
	}
	return ""
}

func questionType(q gjson.Result) string {
	if t := str(q.Get("type")); t != "" {
		return t
	}
	return str(q.Get("kind"))
}

func str(r gjson.Result) string {
	if r.Type != gjson.String {
		return ""
	}
	return r.Str
}
