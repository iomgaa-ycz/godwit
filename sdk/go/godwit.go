// Package godwit is a thin client for the HTTP interface of a Godwit gateway.
//
// [Client.Chat] and [Client.SystemOne] make model calls with an API key.
// [Client.Admin] covers the management interface with a management token.
//
// The gateway retries, cools down and queues upstream calls by itself. The client
// only resends a request that got no complete HTTP answer: model calls and
// management reads, at most Options.MaxAttempts times. It never resends a
// management write and never follows a redirect, and it reads neither keys nor
// proxy settings from the environment.
//
// A call that fails after it was sent returns an [*Error]. Use [errors.Is] with
// [ErrGatewayUnavailable] and the other Err variables to tell the kinds apart, and
// [errors.As] to read its fields. An invalid argument is reported before anything
// is sent, as a plain error that is not an [*Error].
package godwit

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultAttempts = 3

// Options configures a [Client]. The zero value of every field is valid.
//
// APIKey is needed for model calls and AdminToken (a personal token that starts
// with gwa_) for management calls; each is sent only with its own kind of call.
//
// Project, Policy and Deadline are defaults for model calls, sent as X-Godwit
// headers. Empty or zero sends no header. A request can override each of them.
//
// MaxAttempts is the total number of attempts for one call, the first one
// included; 0 means 3 and 1 turns resending off.
//
// HTTPClient replaces the transport, for example to add a proxy or client
// certificates. The client works on a copy: it never follows redirects, keeps no
// cookies, and uses its own transport when HTTPClient.Transport is nil. Do not
// set HTTPClient.Timeout because an elapsed timeout aborts mid-response and
// triggers resending; use Deadline or context instead.
type Options struct {
	APIKey      string
	AdminToken  string
	Project     string
	Policy      string
	Deadline    time.Duration
	MaxAttempts int
	HTTPClient  *http.Client
}

type secret func() string

func hideSecret(value string) secret {
	if value == "" {
		return nil
	}
	return func() string { return value }
}

func (s secret) value() string {
	if s == nil {
		return ""
	}
	return s()
}

// Client calls one Godwit gateway. It is safe for concurrent use and must not
// be copied by value.
//
// Admin holds the management methods.
type Client struct {
	Admin *Admin

	http        http.Client
	base        string
	apiKey      secret
	adminToken  secret
	defaults    controls
	maxAttempts int
	redactor    *redactor
	timing      timing
}

// New returns a client for the gateway at baseURL, the HTTP or HTTPS address of
// the service without /v1. The address must not hold credentials, a query or a
// fragment.
func New(baseURL string, opts Options) (*Client, error) {
	if opts.MaxAttempts == 0 {
		opts.MaxAttempts = defaultAttempts
	}
	return newClient(baseURL, opts)
}

func newClient(baseURL string, opts Options) (*Client, error) {
	base, err := parseBase(baseURL)
	if err != nil {
		return nil, err
	}
	for name, key := range map[string]string{"APIKey": opts.APIKey, "AdminToken": opts.AdminToken} {
		if strings.ContainsFunc(key, func(r rune) bool { return r < '!' || r > '~' }) {
			return nil, fmt.Errorf("godwit: %s must be printable ASCII without spaces", name)
		}
	}
	if opts.MaxAttempts < 1 {
		return nil, errors.New("godwit: MaxAttempts must not be negative")
	}
	var project, policy *string
	var deadline *time.Duration
	if opts.Project != "" {
		project = &opts.Project
	}
	if opts.Policy != "" {
		policy = &opts.Policy
	}
	if opts.Deadline != 0 {
		deadline = &opts.Deadline
	}
	defaults, err := controls{}.override(project, policy, deadline)
	if err != nil {
		return nil, err
	}
	c := &Client{
		base:        base,
		apiKey:      hideSecret(opts.APIKey),
		adminToken:  hideSecret(opts.AdminToken),
		defaults:    defaults,
		maxAttempts: opts.MaxAttempts,
		redactor:    newRedactor(opts.APIKey, opts.AdminToken),
		timing:      realTiming(),
	}
	if opts.HTTPClient != nil {
		c.http = *opts.HTTPClient
	}
	if c.http.Transport == nil {
		c.http.Transport = defaultTransport
	}
	c.http.Jar = nil
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Admin = &Admin{client: c}
	return c, nil
}

// String returns a redacted description of the client without credentials.
func (c Client) String() string {
	return fmt.Sprintf("godwit.Client(%s)", c.base)
}

// GoString returns a redacted Go-syntax representation of the client without credentials.
func (c Client) GoString() string {
	return fmt.Sprintf("godwit.Client{base:%q}", c.base)
}

// Ptr returns a pointer to v, for the optional fields of requests and filters.
func Ptr[T any](v T) *T {
	return &v
}

func parseBase(baseURL string) (string, error) {
	parsed, err := url.Parse(baseURL)
	switch {
	case err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Hostname() == "":
		return "", errors.New("godwit: the base URL must be an absolute HTTP or HTTPS address")
	case parsed.User != nil || strings.ContainsAny(baseURL, "?#"):
		return "", errors.New("godwit: the base URL must not hold credentials, a query or a fragment")
	}
	return parsed.Scheme + "://" + parsed.Host + strings.TrimRight(parsed.EscapedPath(), "/"), nil
}
