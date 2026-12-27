package openaicompat

import (
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/failclass"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

func errorMessage(body []byte, status int) string {
	if _, msg, ok := failclass.MiniMaxError(body); ok && strings.TrimSpace(msg) != "" {
		return msg
	}
	e := gjson.GetBytes(body, "error")
	if e.Type == gjson.String {
		if s := strings.TrimSpace(e.Str); s != "" {
			return s
		}
	}
	if m := strings.TrimSpace(gjson.GetBytes(body, "error.message").String()); m != "" {
		return m
	}
	if m := strings.TrimSpace(gjson.GetBytes(body, "message").String()); m != "" && gjson.GetBytes(body, "code").Exists() {
		return m
	}
	if t := http.StatusText(status); t != "" {
		return t
	}
	return "upstream error"
}

var okHeaders = http.Header{}

func classify(status int, h http.Header, body []byte, model string, now time.Time) *contract.Failure {
	var f *contract.Failure
	refusalBody := body

	if e := gjson.GetBytes(body, "response.error"); e.IsObject() {
		refusalBody = []byte(e.Raw)
	}
	if note, refused := failclass.PolicyRefusal(refusalBody); refused {
		f = &contract.Failure{Category: contract.ResultInvalid, Refused: true, Status: status, Message: note}
	} else {
		classified := body
		if e := gjson.GetBytes(body, "response.error"); e.IsObject() {
			classified = []byte(`{"error":` + e.Raw + `}`)
			if base := gjson.GetBytes(body, "base_resp"); base.Exists() {
				classified = []byte(`{"error":` + e.Raw + `,"base_resp":` + base.Raw + `}`)
			}
		}
		f = failclass.Classify(status, h, classified, model, now)
		f.Message = errorMessage(body, status)
	}
	f.Type, f.Code, f.Param = failclass.ErrorFields(body)
	if raw := httpsend.ErrorBody(body); raw != nil {
		f.Raw, f.Protocol = raw, Protocol
	}
	return f
}

func classifyFrame(status int, payload []byte, model string, now time.Time) *contract.Failure {
	f := classify(status, okHeaders, payload, model, now)
	if e := gjson.GetBytes(payload, "error"); !e.IsObject() || len(e.Map()) == 0 {
		f.Raw, f.Protocol = nil, ""
	}
	return f
}

func dataError(payload []byte, event string) (int, bool) { return failclass.DataError(payload, event) }
