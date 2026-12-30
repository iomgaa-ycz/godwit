package hook

import (
	"errors"
	"fmt"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	EventFailOpen      = "fail_open"
	EventDegraded      = "degraded"
	EventInternal      = "internal_error"
	EventRefusalStatus = "refusal_status"
	EventWriteFailed   = "write_failed"
	EventOutcomeWrite  = "outcome_write"
)

const (
	SlotIngress   = "ingress"
	SlotKind      = "kind"
	SlotUpstream  = "upstream"
	SlotTranslate = "translate"
	SlotAuth      = "auth"
	SlotCache     = "cache"
	SlotMeter     = "meter"
	SlotStrategy  = "strategy"
	SlotPolicy    = "policy"
	SlotTransform = "transform"
	SlotSink      = "sink"
	SlotStore     = "store"
	SlotAPI       = "api"
)

type failMode uint8

const (
	modeInternal failMode = iota

	modeTransient

	modeSourceDeadModel

	modeFailOpen

	modeDegrade

	modeClosing
)

type Method uint8

const (
	IngressReceive Method = iota + 1
	IngressDecode
	IngressEncode
	IngressWrite
	IngressOther

	IngressStreamClose
	KindCall
	KindComplete
	KindFilter
	KindCacheKey
	KindStorable
	KindSummarize
	KindReplay
	KindReplayClose
	UpstreamSend
	UpstreamOther
	UpstreamThinking
	UpstreamPrefill
	StreamNext
	StreamErrorEvent
	StreamClose
	StreamQuota
	TranslateRequest
	TranslateResponse
	AuthAuthenticate
	CacheLookup
	CacheStore
	MeterReserve
	MeterRecord
	MeterSettle
	MeterRefund
	StrategyOrder
	PolicyTable
	RewriteRequest
	RewriteTry
	RewriteReplyWrap
	SinkWrite
	StoreLoad
	StoreSave
	APIServe
)

type methodInfo struct {
	slot string
	name string
	mode failMode

	refuses bool

	fails bool
}

var methods = map[Method]methodInfo{
	IngressReceive: {SlotIngress, "Receive", modeInternal, true, false},
	IngressDecode:  {SlotIngress, "Decode", modeInternal, true, false},
	IngressEncode:  {SlotIngress, "Encode", modeInternal, false, false},
	IngressWrite:   {SlotIngress, "write", modeInternal, false, false},
	IngressOther:   {SlotIngress, "Protocol", modeInternal, false, false},

	IngressStreamClose: {SlotIngress, "StreamWriter.Close", modeClosing, false, false},

	KindCall:        {SlotKind, "kind", modeInternal, false, false},
	KindComplete:    {SlotKind, "Complete", modeInternal, false, true},
	KindFilter:      {SlotKind, "EventFilter", modeInternal, false, false},
	KindCacheKey:    {SlotKind, "CacheKey", modeDegrade, false, false},
	KindStorable:    {SlotKind, "Storable", modeClosing, false, false},
	KindSummarize:   {SlotKind, "Summarize", modeClosing, false, false},
	KindReplay:      {SlotKind, "Replay", modeDegrade, false, false},
	KindReplayClose: {SlotKind, "replay Close", modeClosing, false, false},

	UpstreamSend:     {SlotUpstream, "Send", modeTransient, false, true},
	UpstreamOther:    {SlotUpstream, "upstream", modeInternal, false, false},
	UpstreamThinking: {SlotUpstream, "ReleaseThinking", modeDegrade, false, false},
	UpstreamPrefill:  {SlotUpstream, "Prefill", modeDegrade, false, false},
	StreamNext:       {SlotUpstream, "Next", modeInternal, false, false},
	StreamErrorEvent: {SlotUpstream, "error event", modeTransient, false, true},
	StreamClose:      {SlotUpstream, "Close", modeClosing, false, false},
	StreamQuota:      {SlotUpstream, "Quota", modeClosing, false, false},

	TranslateRequest:  {SlotTranslate, "Request", modeSourceDeadModel, false, false},
	TranslateResponse: {SlotTranslate, "Response", modeInternal, false, false},

	AuthAuthenticate: {SlotAuth, "Authenticate", modeInternal, false, false},
	CacheLookup:      {SlotCache, "Lookup", modeDegrade, false, false},
	CacheStore:       {SlotCache, "Store", modeClosing, false, false},

	MeterReserve:     {SlotMeter, "Reserve", modeInternal, true, false},
	MeterRecord:      {SlotMeter, "Record", modeClosing, false, false},
	MeterSettle:      {SlotMeter, "Settle", modeClosing, false, false},
	MeterRefund:      {SlotMeter, "Refund", modeClosing, false, false},
	StrategyOrder:    {SlotStrategy, "Order", modeFailOpen, false, false},
	PolicyTable:      {SlotPolicy, "Table", modeInternal, false, false},
	RewriteRequest:   {SlotTransform, "RewriteRequest", modeFailOpen, true, false},
	RewriteTry:       {SlotTransform, "RewriteTry", modeFailOpen, false, false},
	RewriteReplyWrap: {SlotTransform, "WrapReply", modeFailOpen, false, false},
	SinkWrite:        {SlotSink, "Write", modeClosing, false, false},
	StoreLoad:        {SlotStore, "Load", modeInternal, false, false},
	StoreSave:        {SlotStore, "Save", modeClosing, false, false},
	APIServe:         {SlotAPI, "ServeHTTP", modeInternal, false, false},
}

func (m Method) info() methodInfo {
	if i, ok := methods[m]; ok {
		return i
	}
	return methodInfo{slot: "unknown", name: fmt.Sprintf("method %d", m), mode: modeInternal}
}

func (m Method) Slot() string { return m.info().slot }

func (m Method) String() string { return m.info().slot + "." + m.info().name }

type Site struct {
	Method   Method
	PluginID string
}

func (s Site) key(event string) Key {
	return Key{Slot: s.Method.Slot(), PluginID: s.PluginID, Event: event}
}

func (s Site) wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s of plugin %q: %w", s.Method, s.PluginID, err)
}

func (g *Guard) Invoke(s Site, f func() error) error {
	return g.Call(s.key(EventPanic), f)
}

type VerdictKind uint8

const (
	VerdictOK VerdictKind = iota

	VerdictStopped

	VerdictAttemptStopped

	VerdictInternal

	VerdictRefused

	VerdictFailure

	VerdictFailOpen

	VerdictDegraded

	VerdictUnsupported
)

var verdictNames = [...]string{"ok", "stopped", "attempt_stopped", "internal", "refused", "failure", "fail_open", "degraded", "unsupported"}

func (k VerdictKind) String() string {
	if int(k) < len(verdictNames) {
		return verdictNames[k]
	}
	return fmt.Sprintf("verdict(%d)", k)
}

type Verdict struct {
	Judge           string
	InternalMessage string
	AuthPlugin      string
	DeclaredProject string
	KeyID           string
	AllowedAccounts []string
	AllowedModels   []string
	Kind            VerdictKind

	Unsupported *contract.Unsupported

	Reason contract.StopReason

	Failure *contract.Failure

	CoolModelOnly bool

	Reject *contract.Reject

	RetryAfter time.Duration

	Usage contract.Usage

	Quota *contract.QuotaSignal

	Err error
}

func (v Verdict) Outcome() (o contract.Outcome, ok bool) {
	switch v.Kind {
	case VerdictStopped:
		switch v.Reason {
		case contract.StopDeadline:
			return contract.Outcome{Kind: contract.OutcomeDeadline}, true
		case contract.StopRetryBudget:
			return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}, true
		case contract.StopStalled:
			return contract.Outcome{Kind: contract.OutcomeStalled}, true
		case contract.StopCallerGone:
			return contract.Outcome{Kind: contract.OutcomeCanceled}, true
		}
		return contract.Outcome{Kind: contract.OutcomeInternal}, true
	case VerdictInternal:
		return contract.Outcome{Kind: contract.OutcomeInternal}, true
	case VerdictRefused:
		o = v.Reject.Outcome()
		o.RetryAfter = v.RetryAfter
		return o, true
	}
	return contract.Outcome{}, false
}

func (g *Guard) Read(site Site, stop Stop, err error) (result Verdict) {
	internalMessage := ""
	defer func() {
		if result.Kind == VerdictInternal && internalMessage != "" {
			result.InternalMessage = internalMessage
		}
		if result.Kind == VerdictFailure || result.Kind == VerdictUnsupported {
			result.Judge = site.PluginID
		}
	}()
	if err == nil {
		return Verdict{Kind: VerdictOK}
	}
	info := site.Method.info()
	if info.mode == modeClosing {
		return g.soften(site, VerdictDegraded, err)
	}
	stopped := stop.Call != "" || stop.Attempt != ""
	in := g.inspect(site, stopped, err)
	internalMessage = in.internalMessage
	if in.panicked != nil {
		err = fmt.Errorf("unreadable plugin error %s: %w", fmt.Sprint(err), in.panicked)
	}

	var (
		usage contract.Usage
		quota *contract.QuotaSignal
	)
	if site.Method == UpstreamSend && in.failure != nil {
		usage = in.failure.Usage
		if in.failureErr == nil {
			quota = in.failure.Quota
		}
	}
	if stopped {

		g.log.Debug("plugin error read as the kernel's stop",
			"slot", site.Method.Slot(), "method", site.Method.String(), "plugin", site.PluginID,
			"call_stop", stop.Call, "attempt_stop", stop.Attempt, "err", err)
		if stop.Call != "" {
			return Verdict{Kind: VerdictStopped, Reason: stop.Call, Usage: usage, Quota: quota, Err: err}
		}
		return Verdict{
			Kind: VerdictAttemptStopped, Reason: stop.Attempt, Usage: usage, Quota: quota, Err: err,
			Failure: &contract.Failure{Category: contract.Transient, Message: "attempt stopped by the kernel", Err: err},
		}
	}

	var (
		v   Verdict
		why string
	)
	switch {
	case in.panicked != nil:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "reading the plugin's error panicked"
	case in.stopped:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "a stop the kernel did not make"
	case in.internal:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "internal error"
	case in.hasUnsupported && in.unsupported == nil:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "a nil *Unsupported"
	case in.hasUnsupported && site.Method == TranslateRequest:
		return Verdict{Kind: VerdictUnsupported, Unsupported: in.unsupported, Err: err}
	case in.hasUnsupported:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "Unsupported outside request translation"
	case info.refuses && in.hasReject && in.reject == nil:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "a nil *Reject"
	case info.refuses && in.hasReject:
		v = g.refuse(site, in.reject, in.rejectErr)
		v.RetryAfter = in.retryAfter
		return v
	case info.fails && in.hasFailure && in.failure == nil:
		v, why = Verdict{Kind: VerdictInternal, Err: err}, "a nil *Failure"
	case info.fails && in.hasFailure && in.failureErr != nil:
		v, why = Verdict{Kind: VerdictInternal, Err: fmt.Errorf("invalid failure: %w: %w", in.failureErr, err)}, "invalid failure"
	case info.fails && in.hasFailure:
		v = Verdict{Kind: VerdictFailure, Failure: in.failure, Err: err}
	case in.hasFailure && info.mode != modeSourceDeadModel:

		v, why = Verdict{Kind: VerdictInternal, Err: err}, "a failure from a method that gives none"
	default:
		switch info.mode {
		case modeTransient:
			v = Verdict{
				Kind: VerdictFailure, Err: err,
				Failure: &contract.Failure{Category: contract.Transient, Message: "unclassified error", Err: err},
			}
		case modeSourceDeadModel:
			v = Verdict{
				Kind: VerdictFailure, Err: err, CoolModelOnly: true,
				Failure: &contract.Failure{Category: contract.SourceDead, Message: "request cannot be translated", Err: err},
			}
		default:
			v, why = Verdict{Kind: VerdictInternal, Err: err}, "plugin error"
		}
	}

	switch info.mode {
	case modeFailOpen:
		v = g.soften(site, VerdictFailOpen, v.Err)
	case modeDegrade:
		v = g.soften(site, VerdictDegraded, v.Err)
	default:
		if v.Kind == VerdictInternal {
			v = g.internal(site, why, v.Err)
		}
	}
	v.Usage, v.Quota = usage, quota
	return v
}

type inspected struct {
	panicked        error
	stopped         bool
	internal        bool
	internalMessage string
	hasReject       bool
	reject          *contract.Reject
	rejectErr       error
	retryAfter      time.Duration
	hasFailure      bool
	failure         *contract.Failure
	failureErr      error
	hasUnsupported  bool
	unsupported     *contract.Unsupported
}

func (g *Guard) inspect(site Site, stopped bool, err error) (in inspected) {
	if !stopped {
		perr := g.Invoke(site, func() error {
			in = inspect(err)
			if site.Method.info().refuses && in.refusal() {
				in.retryAfter = retryAfter(in.reject.Err)
			}
			return nil
		})
		if perr != nil {
			in = inspected{panicked: perr}
		}
		return in
	}
	defer func() {
		if r := recover(); r != nil {
			g.Count(site.key(EventPanic))
			in = inspected{panicked: &contract.InternalError{
				Message: fmt.Sprintf("plugin %q in slot %q", site.PluginID, site.Method.Slot()),
				Err:     fmt.Errorf("panic reading its error: %v", r),
			}}
		}
	}()
	return inspect(err)
}

func (in inspected) refusal() bool {
	return in.reject != nil && !in.stopped && !in.internal && !in.hasUnsupported
}

func retryAfter(err error) time.Duration {
	var hint interface{ RetryAfter() time.Duration }
	if !errors.As(err, &hint) {
		return 0
	}
	return max(hint.RetryAfter(), 0)
}

func inspect(err error) inspected {
	var (
		in inspected
		st *contract.Stopped
		ie *contract.InternalError
	)
	in.stopped = errors.As(err, &st)
	in.internal = errors.As(err, &ie)
	if ie != nil {
		in.internalMessage = ie.Message
	}
	in.hasUnsupported = errors.As(err, &in.unsupported)
	if in.hasReject = errors.As(err, &in.reject); in.reject != nil {
		in.rejectErr = in.reject.Validate()
	}
	if in.hasFailure = errors.As(err, &in.failure); in.failure != nil {
		in.failureErr = in.failure.Validate()
	}
	return in
}

func (g *Guard) internal(site Site, why string, err error) Verdict {
	g.Count(site.key(EventInternal))
	g.log.Error("plugin failed: internal error",
		"slot", site.Method.Slot(), "method", site.Method.String(), "plugin", site.PluginID,
		"why", why, "err", err)
	v := Verdict{Kind: VerdictInternal, Err: err}
	v.InternalMessage = g.inspect(site, false, err).internalMessage
	return v
}

func (g *Guard) soften(site Site, kind VerdictKind, err error) Verdict {
	event := EventDegraded
	if kind == VerdictFailOpen {
		event = EventFailOpen
	}
	g.Count(site.key(event))
	g.log.Warn("plugin failed: "+kind.String(),
		"slot", site.Method.Slot(), "method", site.Method.String(), "plugin", site.PluginID, "err", err)
	return Verdict{Kind: kind, Err: err}
}

func (g *Guard) Refuse(site Site, r *contract.Reject) Verdict {
	if r == nil {
		return g.internal(site, "a nil *Reject", errors.New("nil *Reject"))
	}
	return g.refuse(site, r, r.Validate())
}

func (g *Guard) refuse(site Site, r *contract.Reject, invalid error) Verdict {
	if invalid != nil {
		g.Count(site.key(EventRefusalStatus))
		g.log.Warn("refusal with an invalid status, sent as 403",
			"slot", site.Method.Slot(), "method", site.Method.String(), "plugin", site.PluginID, "err", invalid)
	}
	return Verdict{Kind: VerdictRefused, Reject: r, Err: r}
}
