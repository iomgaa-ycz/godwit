package contract

import (
	"context"
	"net/http"
	"net/netip"
	"time"
)

type Call struct {
	ID string

	Caller Caller

	Kind string

	Protocol string

	Model string

	Stream bool

	Deadline time.Time

	Estimate Usage

	Session string

	Turn       int
	WithinTurn bool

	DirectKey bool

	Pool string

	Controls Controls

	Body []byte

	IR any
}

type Envelope struct {
	Kind string

	Keys []Credential

	Header http.Header

	PeerIP netip.Addr

	UpstreamKey Credential

	Controls Controls

	Body []byte
}

type Decoded struct {
	IR      any
	Model   string
	Stream  bool
	Session string

	Turn       int
	WithinTurn bool
}

type Target struct {
	AccountID string

	Adapter string

	Model string
}

type AttemptRequest struct {
	Body []byte

	Protocol string

	IR any
}

type Attempt struct {
	CallID string

	Seq int

	Sub bool

	Target Target

	Request AttemptRequest
}

type SubAttempter interface {
	SubAttempt(ctx context.Context, ir any) (*Result, error)
}
