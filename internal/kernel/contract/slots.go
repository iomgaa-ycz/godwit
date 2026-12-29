package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

type Route struct {
	Method string
	Path   string
}

type Ingress interface {
	Protocol() string

	Receive(ctx context.Context, r *http.Request) (Envelope, error)

	Decode(ctx context.Context, env *Envelope, body []byte) (Decoded, error)

	Encode(ctx context.Context, call *Call, ir any) ([]byte, error)

	WriteResult(ctx context.Context, w http.ResponseWriter, call *Call, res *Result) error

	WriteOutcome(ctx context.Context, w http.ResponseWriter, o Outcome) error
}

type StreamIngress interface {
	Ingress

	OpenStream(ctx context.Context, w http.ResponseWriter, call *Call) (StreamWriter, error)
}

type StreamWriter interface {
	Event(ctx context.Context, ev Event) error

	KeepAlive(ctx context.Context) error

	Fail(ctx context.Context, o Outcome) error

	Close()
}

type AuthVerdict struct {
	DeclaredProject string
	KeyID           string
	Caller          *Caller
	Reject          *Reject

	AllowedAccounts []string
	AllowedModels   []string
}

type Auth interface {
	Authenticate(ctx context.Context, env *Envelope) (AuthVerdict, error)
}

type RequestInfo struct {
	Kind     string
	Protocol string
	Caller   Caller
}

type RequestRewriter interface {
	RewriteRequest(ctx context.Context, info RequestInfo, body []byte) ([]byte, error)
}

type TryRewriter interface {
	RewriteTry(ctx context.Context, call *Call, to Target, body []byte) ([]byte, error)
}

type ReplyRewriter interface {
	WrapReply(ctx context.Context, call *Call, w http.ResponseWriter) (wrapped http.ResponseWriter, done func())
}

type Transform struct {
	Request RequestRewriter
	Try     TryRewriter
	Reply   ReplyRewriter
}

type Cache interface {
	Lookup(ctx context.Context, call *Call, key string) (*Result, error)
	Store(ctx context.Context, call *Call, key string, res *Result) error
}

type Settlement struct {
	Outcome OutcomeKind

	CacheHit bool

	CachedUsage Usage
}

type Meter interface {
	Reserve(ctx context.Context, call *Call) error

	Record(ctx context.Context, call *Call, try *Attempt, u Usage) error

	Settle(ctx context.Context, call *Call, s Settlement) error

	Refund(ctx context.Context, call *Call) error
}

type Strategy interface {
	Order(ctx context.Context, call *Call, cands []Candidate) ([]int, error)
}

func ValidatePermutation(n int, order []int) error {
	if len(order) != n {
		return fmt.Errorf("order has %d entries for %d candidates", len(order), n)
	}
	seen := make([]bool, n)
	for _, i := range order {
		if i < 0 || i >= n {
			return fmt.Errorf("order names candidate %d of %d", i, n)
		}
		if seen[i] {
			return fmt.Errorf("order names candidate %d twice", i)
		}
		seen[i] = true
	}
	return nil
}

type Upstream interface {
	Protocol() string

	ParseAccount(settings json.RawMessage) (any, error)

	Prefill(account UpstreamAccount, model string) bool

	Send(ctx context.Context, call *Call, try *Attempt, account UpstreamAccount) (Reply, error)
}

type ThinkingReleaser interface {
	ReleaseThinking(account UpstreamAccount, model string) (bool, error)
}

type QuotaQuerier interface {
	Upstream

	QueryQuota(ctx context.Context, account UpstreamAccount) (QuotaSignal, error)

	QuotaInterval(account UpstreamAccount) time.Duration
}

type QuotaRestorer interface {
	Upstream

	RestoreQuota(ctx context.Context, account UpstreamAccount, cause RestoreCause) (RestoreResult, error)

	RestoreInterval(account UpstreamAccount) time.Duration
}

type ModelLister interface {
	Upstream

	ListModels(ctx context.Context, account UpstreamAccount) ([]ListedModel, error)
}

type ListedModel struct {
	Name string
}

type RestoreCause int

const (
	RestoreNoCandidate RestoreCause = iota + 1
	RestoreScheduled
	RestoreManual
)

var ErrRestoreUncertain = errors.New("quota restoration outcome is uncertain")

type RestoreResult struct {
	Restored bool
	Quota    *QuotaSignal
}

type Translator interface {
	Request(ctx context.Context, call *Call, try *Attempt, body []byte) ([]byte, error)

	Response(ctx context.Context, call *Call, try *Attempt) (ResponseTranslator, error)
}

type ResponseTranslator interface {
	Event(ctx context.Context, ev Event) ([]Event, error)

	Result(ctx context.Context, res *Result) (*Result, error)
}

type Observer interface {
	ObserveRecord(ctx context.Context, rec Record)
	ObserveEvent(ctx context.Context, call *Call, try *Attempt, ev Event)
}

type Sink interface {
	Write(ctx context.Context, recs []Record) error
}

type Store interface {
	Load(ctx context.Context) (State, error)

	Save(ctx context.Context, s State) error
}

type RecordObserver interface {
	ObserveRecord(ctx context.Context, rec Record)
}
