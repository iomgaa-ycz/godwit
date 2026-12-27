package anthropic

import (
	"net/http"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/failclass"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/tidwall/gjson"
)

func errorMessage(body []byte, status int) string {
	if _, msg, ok := failclass.MiniMaxError(body); ok && strings.TrimSpace(msg) != "" {
		return msg
	}
	e := gjson.GetBytes(body, "error")
	if e.Type == gjson.String && strings.TrimSpace(e.Str) != "" {
		return e.Str
	}
	if m := strings.TrimSpace(e.Get("message").String()); m != "" {
		return m
	}
	if s := http.StatusText(status); s != "" {
		return s
	}
	return "upstream error"
}

func scalar(r gjson.Result) string {
	switch r.Type {
	case gjson.String:
		return r.Str
	case gjson.Number:
		return r.Raw
	}
	return ""
}

func errorFields(body []byte) (typ, code, param string) {
	if _, _, ok := failclass.MiniMaxError(body); ok {
		return failclass.ErrorFields(body)
	}
	e := gjson.GetBytes(body, "error")
	return scalar(e.Get("type")), scalar(e.Get("code")), scalar(e.Get("param"))
}

func classify(status int, h http.Header, body []byte, model string, now time.Time) *contract.Failure {
	var f *contract.Failure
	if note, refused := failclass.PolicyRefusal(body); refused {
		f = &contract.Failure{Category: contract.ResultInvalid, Refused: true, Status: status, Message: note}
	} else {
		f = failclass.Classify(status, h, body, model, now)

		if _, _, miniMax := failclass.MiniMaxError(body); !miniMax {
			_, code, _ := errorFields(body)
			switch code {
			case "1311":
				f.Category, f.Pushback = contract.SourceDead, false
				f.Cooldown = failclass.ModelUnservedCooldown(model, now)
			case "1313":
				f.Category, f.Pushback, f.Cooldown = contract.Transient, true, nil
			}
		}
		f.Message = errorMessage(body, status)
	}
	f.Type, f.Code, f.Param = errorFields(body)
	if raw := httpsend.ErrorBody(body); raw != nil {
		f.Raw, f.Protocol = raw, Protocol
	}
	return f
}

func classifyFrame(body []byte, model string, now time.Time) *contract.Failure {
	if _, _, ok := failclass.MiniMaxError(body); ok {
		status, _ := failclass.DataError(body, "")
		return classify(status, nil, body, model, now)
	}
	status := http.StatusBadGateway
	explicit := false
	for _, path := range []string{"status", "status_code", "error.status", "error.status_code"} {
		if n := int(gjson.GetBytes(body, path).Int()); n >= 400 && n <= 599 {
			status, explicit = n, true
			break
		}
	}
	if !explicit {
		typ, code, _ := errorFields(body)
		for _, value := range []string{typ, code} {
			switch value {
			case "rate_limit_error", "rate_limit_exceeded", "insufficient_quota", "429", "1113", "1302", "1305", "1308", "1309", "1310", "1311", "1313":
				status = http.StatusTooManyRequests
			case "invalid_request_error", "context_length_exceeded":
				status = http.StatusBadRequest
			case "authentication_error":
				status = http.StatusUnauthorized
			case "permission_error":
				status = http.StatusForbidden
			case "request_too_large":
				status = http.StatusRequestEntityTooLarge
			case "overloaded_error":
				status = 529
			}
		}
	}
	return classify(status, nil, body, model, now)
}
