package openaicompat

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	upstreamsse "github.com/iomgaa-ycz/godwit/internal/upstreamkit/sse"
)

func dashScope(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return strings.HasPrefix(h, "dashscope") && strings.HasSuffix(h, ".aliyuncs.com") ||
		strings.HasSuffix(h, ".maas.aliyuncs.com") || h == "maas.qianwenaiapi.com" || strings.HasSuffix(h, ".maas.qianwenaiapi.com")
}

func collectDashScope(s *stream, hdr http.Header) (contract.Reply, error) {
	defer httpsend.CloseBody(ID, s)

	limiter := &dashReadLimit{LimitedReader: io.LimitedReader{R: s.body, N: httpsend.ReplyBodyMost + 1}}
	s.rd = upstreamsse.NewReader(limiter)
	var col dashReply
	var use contract.Usage
	for {
		ev, err := s.Next()
		if err != nil {
			return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "collecting the upstream stream failed", Err: fmt.Errorf("%s: %w", ID, err), Header: hdr, Usage: use}
		}
		use = contract.MergeUsage(use, ev.Usage)

		if s.dec.usage.counted() {
			use = contract.MergeUsage(use, measured(s.dec.usage.usage()))
		}
		if ev.Class == contract.EventError {
			var f *contract.Failure
			if errors.As(ev.Err, &f) {
				f.Header, f.Usage = hdr, use
			}
			return contract.Reply{}, ev.Err
		}
		if ev.Class == contract.EventEnd {

			if limiter.exceeded {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "collected upstream reply is too large", Header: hdr, Usage: use}
			}
			b, err := col.finish()
			if err != nil {
				var f *contract.Failure
				if errors.As(err, &f) {
					f.Header, f.Usage = hdr, use
					return contract.Reply{}, f
				}
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "collecting the upstream reply failed", Err: err, Header: hdr, Usage: use}
			}
			r, _, finish, err := parseWhole(b)
			if err != nil {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "decoding the collected reply failed", Err: httpsend.RedactErr(err, s.key, s.proxies...), Header: hdr, Usage: use}
			}
			return contract.Reply{Result: &contract.Result{Raw: b, Protocol: Protocol, Payload: r, Usage: use, FinishReason: finish}, Header: hdr}, nil
		}
		if len(ev.Raw) > 0 {
			if err := col.add(ev.Raw); err != nil {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "collecting the upstream reply failed", Err: httpsend.RedactErr(err, s.key, s.proxies...), Header: hdr, Usage: use}
			}
		}
	}
}

type dashReadLimit struct {
	io.LimitedReader
	exceeded bool
}

func (r *dashReadLimit) Read(p []byte) (int, error) {
	if r.N <= 0 {
		r.exceeded = true
		return 0, errors.New("collected upstream reply is too large")
	}
	n, err := r.LimitedReader.Read(p)
	if r.N <= 0 {
		r.exceeded = true
		return n, errors.New("collected upstream reply is too large")
	}
	return n, err //nolint:wrapcheck
}
