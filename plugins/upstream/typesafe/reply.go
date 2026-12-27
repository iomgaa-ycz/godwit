package typesafe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/failclass"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	measureInput  = "input_tokens"
	measureOutput = "output_tokens"
)

func whole(ctx context.Context, res *http.Response, key contract.Credential, hdr http.Header, proxies ...*url.URL) (contract.Reply, error) {
	defer httpsend.CloseBody(ID, res.Body)
	fail := func(f *contract.Failure) (contract.Reply, error) {
		f.Header = hdr
		return contract.Reply{}, f
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ReplyBodyMost+1))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return contract.Reply{}, fmt.Errorf("%s: read the reply: %w", ID, cerr)
		}
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "reading the upstream reply failed",
			Err:      httpsend.RedactErr(err, key, proxies...),
		})
	}
	if len(b) > httpsend.ReplyBodyMost {
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  fmt.Sprintf("upstream reply is over %d bytes", httpsend.ReplyBodyMost),
		})
	}
	if !json.Valid(b) {
		return fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "upstream reply is not JSON",
		})
	}

	return contract.Reply{Result: &contract.Result{
		Raw:      b,
		Protocol: Protocol,
		Payload:  b,
		Usage:    usageOf(b),
	}, Header: hdr}, nil
}

func httpError(ctx context.Context, res *http.Response, model string, key contract.Credential, hdr http.Header, proxies ...*url.URL) error {
	defer httpsend.CloseBody(ID, res.Body)
	b, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("%s: read the error reply: %w", ID, cerr)
		}
		return &contract.Failure{
			Category: contract.Transient,
			Status:   res.StatusCode,
			Message:  "reading the upstream's error reply failed",
			Err:      httpsend.RedactErr(err, key, proxies...),
			Header:   hdr,
		}
	}
	f := classify(res.StatusCode, res.Header, b, model, time.Now())
	httpsend.RedactFailure(f, key, proxies...)
	f.Header = hdr
	return f
}

func classify(status int, h http.Header, body []byte, model string, now time.Time) *contract.Failure {
	var f *contract.Failure
	switch {
	case status < http.StatusBadRequest:
		f = &contract.Failure{Category: contract.Transient, Status: status}
	case status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity:
		f = &contract.Failure{Category: contract.RequestRejected, Status: status}
	case failclass.RequestAtFault(status, body):
		f = &contract.Failure{Category: contract.RequestRejected, Status: status}
	default:
		f = failclass.Classify(status, h, body, model, now)
	}
	msg, envelope := readMessage(body)
	f.Message = withStatusText(status, msg)
	f.Type = errorType(body)
	if raw := httpsend.ErrorBody(body); raw != nil && !envelope {
		f.Raw, f.Protocol = raw, Protocol
	}
	f.Usage = usageOf(body)
	return f
}

func readMessage(body []byte) (msg string, envelope bool) {
	if !gjson.ValidBytes(body) {
		return "", false
	}
	msg = str(gjson.GetBytes(body, "message"))
	if msg == "" {
		msg = str(gjson.GetBytes(body, "error.message"))
	}
	if msg == "" {
		msg = describeDetail(gjson.GetBytes(body, "detail"))
	}
	if errs := gjson.GetBytes(body, "errors"); msg == "" && errs.IsArray() && len(errs.Array()) > 0 {
		envelope = true
		var parts []string
		for _, e := range errs.Array() {
			if m := str(e.Get("message")); m != "" {
				parts = append(parts, m)
			}
		}
		msg = strings.Join(parts, "; ")
	}
	return msg, envelope
}

func withStatusText(status int, msg string) string {
	if msg != "" {
		return msg
	}
	if t := http.StatusText(status); t != "" {
		return t
	}

	return "upstream status " + strconv.Itoa(status)
}

func errorType(body []byte) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	if d := gjson.GetBytes(body, "detail"); d.IsObject() {
		return str(d.Get("error_type"))
	}
	return ""
}

func describeDetail(d gjson.Result) string {
	switch {
	case d.Type == gjson.String:
		return d.Str
	case d.IsObject():
		return str(d.Get("message"))
	case d.IsArray():
		var parts []string
		for _, item := range d.Array() {
			if !item.IsObject() {
				continue
			}
			msg := item.Get("msg")
			if msg.Type != gjson.String {
				continue
			}
			var loc []string
			if raw := item.Get("loc"); raw.IsArray() {
				for _, seg := range raw.Array() {
					if seg.Type == gjson.String && seg.Str != "body" {
						loc = append(loc, seg.Str)
					}
				}
			}
			if len(loc) > 0 {
				parts = append(parts, strings.Join(loc, ".")+": "+msg.Str)
			} else {
				parts = append(parts, msg.Str)
			}
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func str(r gjson.Result) string {
	if r.Type == gjson.String {
		return r.Str
	}
	return ""
}

func usageOf(body []byte) contract.Usage {
	if !gjson.ValidBytes(body) {
		return nil
	}
	var u contract.Usage
	for _, name := range []string{measureInput, measureOutput} {
		v := gjson.GetBytes(body, "usage."+name)
		if v.Type != gjson.Number || math.IsInf(v.Num, 0) || math.IsNaN(v.Num) {
			continue
		}
		if u == nil {
			u = contract.Usage{}
		}
		u[name] = contract.Quantity{Value: max(v.Num, 0), Source: contract.SourceMeasured}
	}
	return u
}
