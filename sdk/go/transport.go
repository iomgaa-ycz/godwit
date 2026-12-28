package godwit

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	connectTimeout = 10 * time.Second
	backoffBase    = 2 * time.Second
	backoffMax     = 30 * time.Second
	backoffSteps   = 5
)

var defaultTransport http.RoundTripper = &http.Transport{
	Proxy:                 nil,
	DialContext:           (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          200,
	MaxIdleConnsPerHost:   100,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   connectTimeout,
	ExpectContinueTimeout: time.Second,
}

type timing struct {
	now         func() time.Time
	sleep       func(context.Context, time.Duration) error
	random      func() float64
	localMargin time.Duration
	adminLimit  time.Duration
}

func realTiming() timing {
	return timing{
		now:         time.Now,
		sleep:       sleep,
		random:      rand.Float64,
		localMargin: 30 * time.Second,
		adminLimit:  150 * time.Second,
	}
}

func sleep(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck
	}
}

type request struct {
	operation string
	method    string
	target    string
	headers   http.Header
	body      []byte
	deadline  time.Duration
	limit     time.Duration
	resend    bool
	redactor  *redactor
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a *answer) success() bool {
	return a.status >= 200 && a.status < 300
}

type watch struct {
	next     http.RoundTripper
	answered bool
}

func (w *watch) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := w.next.RoundTrip(request)
	w.answered = err == nil
	return response, err //nolint:wrapcheck
}

func (c *Client) send(caller context.Context, call *request) (*answer, int, error) {
	ctx, start, remaining := caller, c.timing.now(), call.deadline
	if call.deadline > 0 {
		limit := call.deadline + min(c.timing.localMargin, math.MaxInt64-call.deadline)
		limited, cancel := context.WithTimeout(caller, limit)
		defer cancel()
		ctx = limited
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, c.transportError(caller, call.redactor, 0, err)
	}
	for attempts := 1; ; attempts++ {
		got, resend, err := c.attempt(ctx, call, remaining)
		if err == nil {
			return got, attempts, nil
		}
		failure := c.transportError(caller, call.redactor, attempts, err)
		if !resend || !call.resend || ctx.Err() != nil || attempts >= c.maxAttempts {
			return nil, attempts, failure
		}
		wait := backoff(attempts, c.timing.random())
		if call.deadline > 0 && call.deadline-c.timing.now().Sub(start)-wait <= 0 {
			return nil, attempts, failure
		}
		slog.WarnContext(ctx, "godwit: no complete answer, sending the request again",
			"operation", call.operation, "attempt", attempts, "max_attempts", c.maxAttempts, "fault", fault(err), "wait", wait)
		if err := c.timing.sleep(ctx, wait); err != nil {
			return nil, attempts, c.transportError(caller, call.redactor, attempts, err)
		}
		if call.deadline > 0 {
			remaining = call.deadline - c.timing.now().Sub(start)
			if remaining <= 0 {
				return nil, attempts, failure
			}
		}
	}
}

func (c *Client) attempt(ctx context.Context, call *request, deadline time.Duration) (*answer, bool, error) {
	if call.limit > 0 {
		limited, cancel := context.WithTimeout(ctx, call.limit)
		defer cancel()
		ctx = limited
	}
	var body io.Reader
	if call.body != nil {
		body = bytes.NewReader(call.body)
	}
	outgoing, err := http.NewRequestWithContext(ctx, call.method, c.base+call.target, body)
	if err != nil {
		return nil, false, fmt.Errorf("build the request: %w", err)
	}
	outgoing.Header = call.headers.Clone()
	outgoing.Header.Set("Accept-Encoding", "gzip")
	if call.body != nil {
		outgoing.Header.Set("Content-Type", "application/json")
	}
	if deadline > 0 {
		outgoing.Header.Set(deadlineHeader, formatDeadline(deadline))
	}
	observed := &watch{next: c.http.Transport}
	client := c.http
	client.Transport = observed
	response, err := client.Do(outgoing)
	if err != nil {
		return nil, !observed.answered, err //nolint:wrapcheck
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, true, fmt.Errorf("read the answer: %w", err)
	}
	if strings.EqualFold(response.Header.Get("Content-Encoding"), "gzip") && len(content) > 0 {
		if content, err = gunzip(content); err != nil {
			return nil, false, fmt.Errorf("decode the gzip answer: %w", err)
		}
	}
	return &answer{status: response.StatusCode, header: response.Header, body: content}, false, nil
}

func (c *Client) transportError(caller context.Context, redact *redactor, attempts int, err error) *Error {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	return &Error{Attempts: attempts, kind: ErrTransport, cause: caller.Err(), detail: redact.text(err.Error())}
}

func gunzip(content []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return io.ReadAll(reader) //nolint:wrapcheck
}

func backoff(attempt int, random float64) time.Duration {
	wait := min(backoffBase<<min(attempt-1, backoffSteps), backoffMax)
	return time.Duration(float64(wait) * (0.5 + random))
}

func fault(err error) string {
	var network net.Error
	var operation *net.OpError
	switch {
	case errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &operation) && operation.Op == "dial":
		return "cannot connect"
	}
	return "connection lost"
}
