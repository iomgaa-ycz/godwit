package engine

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

type run struct {
	trace            *callTrace
	e                *Engine
	g                *hook.Guard
	set              *pluginrt.Set
	in               hook.Part[contract.Ingress]
	w                http.ResponseWriter
	progress         *hook.ResponseProgress
	started          time.Time
	released         bool
	releasedThinking bool
	forwarded        []contract.Event
	alive            *keepalive
	streamMu         sync.Mutex
	streamHeader     http.Header
	streamAccount    string
	streamWrites     int
	watchdog         *streamWatchdog
	r                *http.Request
	id               string

	opts Options

	upstreamKey contract.Credential

	model    string
	project  string
	proj     *projectRef
	access   access
	pool     *account.Scope
	modelKey string

	own ownCall

	defaults      contract.GovernanceDefaults
	deadlineStart time.Time

	led ledger

	itemMu   sync.Mutex
	live     liveState
	counters callCounters

	lastMessage        string
	unsupportedMessage string

	pin pinned

	restoreAsked bool

	subEnd *subEnd

	continuationFailure *contract.Failure

	translationFailed *contract.Failure

	scope    *hook.CallScope
	kind     hook.Part[contract.Kind]
	measures []contract.Measure

	call    *contract.Call
	tries   []hook.Part[contract.TryRewriter]
	replies []hook.Part[contract.ReplyRewriter]

	wr    *hook.Writer
	meter *hook.MeterSession
	cache *hook.CacheSession

	seq int

	sent        int
	unsupported *contract.Unsupported

	excluded map[account.CandidateKey]struct{}

	safetyRefusalEnded bool

	deadlineWait bool

	latest *attempt

	hit      bool
	hitUsage contract.Usage

	subMu sync.Mutex
	ended bool

	subAnswered bool

	projectPermit *admission.Permit
}

type ownCall struct {
	policyName  string
	policy      callPolicy
	protocol    string
	stream      bool
	body        []byte
	ir          any
	cacheBypass bool

	session string
	turn    int
	within  bool
}

func (c *run) direct() bool { return !c.upstreamKey.IsZero() }

func newRun(e *Engine, set *pluginrt.Set, in hook.Part[contract.Ingress], w http.ResponseWriter, r *http.Request) *run {
	w, progress := hook.TrackResponse(w)
	c := &run{
		progress: progress,
		e:        e, g: e.g, set: set, in: in, w: w, r: r, opts: *e.opts.Load(),
		led:      ledger{perAccount: map[string]int{}},
		excluded: make(map[account.CandidateKey]struct{}),
	}
	if len(set.Observers()) > 0 {
		c.trace = &callTrace{}
		progress.EnableRecording()
	}
	return c
}

func (c *run) serve() {
	c.started = time.Now()
	c.id = c.e.ids.Next(c.started)
	c.e.flight.add(c)
	o := contract.Outcome{Kind: contract.OutcomeInternal}
	defer func() {
		if p := recover(); p != nil {
			c.e.count(EventEnginePanic)
			c.e.log.Error("call engine panicked; the call ends as an internal error",
				"call", c.id, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			c.close(contract.Outcome{Kind: contract.OutcomeInternal})
			panic(p)
		}
		c.close(o)
	}()
	o = c.handle()
}

func (c *run) handle() contract.Outcome {
	site := hook.Site{Method: hook.IngressReceive, PluginID: c.in.PluginID}
	env, err := hook.Do(c.g, site, func() (contract.Envelope, error) {
		return c.in.Impl.Receive(c.r.Context(), c.r)
	})
	if err != nil {
		stop := hook.Stop{}
		if c.r.Context().Err() != nil {
			stop.Call = contract.StopCallerGone
		}
		return c.early(c.outcomeOf(c.g.Read(site, stop, err)))
	}

	c.upstreamKey, env.UpstreamKey = env.UpstreamKey, contract.Credential{}
	c.setKind(env.Kind)
	env.Header = contract.EnvelopeHeader(env.Header)

	if !c.direct() && hasHeader(env.Header, contract.HeaderDirectKey) {
		c.e.count(EventDirectKeyFlagWithoutKey)
		c.e.log.Warn("the request has the flag for an upstream key of its own and no upstream key, "+
			"which its ingress should have refused; refused with 400",
			"call", c.id, "ingress", c.in.PluginID)
		return c.early(errDirectKeyMissing.Outcome())
	}

	kind, ok := c.set.Kind(env.Kind)
	if !ok {
		c.e.count(EventKindMissing)
		c.e.log.Error("no plugin serves the call kind the ingress named; internal error",
			"call", c.id, "kind", env.Kind, "ingress", c.in.PluginID)
		return c.early(contract.Outcome{Kind: contract.OutcomeInternal})
	}
	c.kind = kind

	if o, ok := c.readDefaults(); !ok {
		return c.early(o)
	}
	c.deadlineStart = time.Now()
	deadline := time.Time{}
	if env.Controls.Deadline > 0 {
		deadline = c.deadlineStart.Add(env.Controls.Deadline)
		c.setDeadline(env.Controls.Deadline, contract.DeadlineFromHeader)
	}

	c.scope = hook.NewCallScope(c.r.Context(), deadline)
	defer c.scope.End()
	return c.scoped(&env, deadline)
}

func (c *run) early(o contract.Outcome) contract.Outcome {
	if o.Kind == contract.OutcomeCanceled {
		return o
	}
	s := hook.NewCallScope(c.r.Context(), time.Time{})
	defer s.End()
	c.wr = c.g.NewWriter(s, c.in, c.w, nil, nil, c.progress)
	c.wr.Fail(o, c.responseHeaders(nil, nil, o.Kind))
	return o
}

func (c *run) readDefaults() (o contract.Outcome, ok bool) {
	d, v := kindCall(c, func(k contract.Kind) (contract.GovernanceDefaults, error) { return k.Defaults(), nil })
	if v.Kind != hook.VerdictOK {
		return c.outcomeOf(v), false
	}
	if err := checkDefaults(d); err != nil {
		return c.outcomeOf(c.kindBroke(c.stop(), err.Error())), false
	}
	c.defaults = d
	return contract.Outcome{}, true
}

func checkDefaults(d contract.GovernanceDefaults) error {
	switch {
	case d.Retries < 0:
		return fmt.Errorf("negative default retries %d", d.Retries)
	case d.BackoffBase < 0:
		return fmt.Errorf("negative default backoff base %v", d.BackoffBase)
	case d.BackoffMax < 0:
		return fmt.Errorf("negative default backoff max %v", d.BackoffMax)
	case d.RoundWaitMax < 0:
		return fmt.Errorf("negative default round wait max %v", d.RoundWaitMax)
	case d.FirstEventTimeout < 0:
		return fmt.Errorf("negative default first event timeout %v", d.FirstEventTimeout)
	case d.EventGapTimeout < 0:
		return fmt.Errorf("negative default event gap timeout %v", d.EventGapTimeout)
	case d.Deadline < 0:
		return fmt.Errorf("negative default deadline %v", d.Deadline)
	case d.BackoffBase > d.BackoffMax:
		return fmt.Errorf("default backoff base %v is above the backoff max %v", d.BackoffBase, d.BackoffMax)
	case d.Retries > 0 && d.BackoffBase == 0:
		return fmt.Errorf("default %d retries and a backoff base of zero: a retry needs a backoff to start from", d.Retries)
	}
	return nil
}

var errCannotStream = &contract.Reject{Status: http.StatusBadRequest, Message: "this call kind cannot stream"}

var errIngressCannotStream = &contract.Reject{Status: http.StatusBadRequest, Message: "this inbound protocol cannot stream"}

var (
	errDirectKeyOff = &contract.Reject{
		Status: http.StatusForbidden, Code: "direct_key_disabled",
		Message: "this server does not accept an upstream key brought by the caller",
	}

	errDirectKeyDenied = &contract.Reject{
		Status: http.StatusForbidden, Code: "direct_key_not_allowed",
		Message: "this key may not bring its own upstream key",
	}

	errDirectKeyMissing = &contract.Reject{
		Status: http.StatusBadRequest, Code: "direct_key_missing",
		Message: "the request asks to use an upstream key of its own and brings none",
	}

	errNoTemplate = &contract.Reject{
		Status: http.StatusBadRequest, Code: "direct_key_no_template",
		Message: "no account is set up to take an upstream key brought by the caller for this model",
	}
)

func (c *run) scoped(env *contract.Envelope, deadline time.Time) contract.Outcome {
	caller, v := c.g.Authenticate(c.scope, c.set.Auth(), env)
	c.authRecord(caller, v)
	if v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	c.project = caller.Tags[contract.TagProject]
	c.proj = c.opts.project(caller)
	c.access = newAccess(c.proj, v)

	if c.direct() {
		switch {
		case !c.opts.AllowDirectKeys:
			return c.fail(errDirectKeyOff.Outcome())
		case !caller.DirectKey:
			return c.fail(errDirectKeyDenied.Outcome())
		}
	}

	protoSite := hook.Site{Method: hook.IngressOther, PluginID: c.in.PluginID}
	proto, err := hook.Do(c.g, protoSite, func() (string, error) { return c.in.Impl.Protocol(), nil })
	if v := c.g.Read(protoSite, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	c.setProtocol(proto)
	transforms := c.set.Transform()
	requests := pick(transforms, func(t contract.Transform) contract.RequestRewriter { return t.Request })
	c.tries = pick(transforms, func(t contract.Transform) contract.TryRewriter { return t.Try })
	c.replies = pick(transforms, func(t contract.Transform) contract.ReplyRewriter { return t.Reply })
	info := contract.RequestInfo{Kind: env.Kind, Protocol: proto, Caller: *caller}
	body, v := c.g.RewriteRequest(c.scope, requests, info, env.Body)
	if v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}

	decSite := hook.Site{Method: hook.IngressDecode, PluginID: c.in.PluginID}
	dec, err := hook.Do(c.g, decSite, func() (contract.Decoded, error) {
		return c.in.Impl.Decode(c.scope.Ctx(), env, body)
	})
	if v := c.g.Read(decSite, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}

	c.model = dec.Model
	c.modelKey = modelkey.Key(dec.Model)
	c.own.stream = dec.Stream
	c.setModel(dec.Model, dec.Stream)
	if len(dec.Session) > 0 && len(dec.Session) <= 256 {
		c.setSession(strings.ToValidUTF8(dec.Session, "�"))
	}

	if !c.access.allowsModel(c.model) {
		return c.fail((&contract.Reject{
			Status:  http.StatusForbidden,
			Code:    "model_not_allowed",
			Message: `model "` + redact.Text(c.model, 256) + `" is not allowed`,
		}).Outcome())
	}

	c.pool = c.poolScope(proto)
	if o, unserved := c.unservedModel(); unserved {
		return c.fail(o)
	}

	c.own = ownCall{
		protocol: proto, stream: dec.Stream, body: body, ir: dec.IR, cacheBypass: env.Controls.CacheBypass,
		session: c.stickKey(dec.Session), turn: dec.Turn, within: dec.WithinTurn,
	}

	name, table, source, rejection := selectPolicy(c.opts, c.proj, c.model, env.Controls.Policy)
	if rejection != nil {
		c.e.count(EventPolicyRejected)
		c.e.log.Warn("requested policy refused", "call", c.id, "model", c.model, "policy", name)
		return c.fail(rejection.Outcome())
	}
	c.own.policyName = name
	c.setPolicy(name, source)
	c.own.policy = mergePolicy(table, c.defaults)
	if c.direct() {
		c.own.policy = directPolicy(c.own.policy, c.defaults)
	}
	if env.Controls.Deadline == 0 {
		limit, source := c.own.policy.Deadline, contract.DeadlineFromKind
		if c.proj != nil && c.proj.Deadline != nil {
			limit, source = *c.proj.Deadline, contract.DeadlineFromProject
		} else if table.Deadline != nil {
			source = contract.DeadlineFromPolicy
		}
		c.setDeadline(limit, source)
		if limit > 0 {
			deadline = c.deadlineStart.Add(limit)
		}
		c.scope.SetDeadline(deadline)
	}

	caps, v := kindCall(c, func(k contract.Kind) (contract.Capabilities, error) { return k.Capabilities(), nil })
	if v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	if dec.Stream && !caps.Streamable {
		return c.fail(errCannotStream.Outcome())
	}

	if _, ok := c.in.Impl.(contract.StreamIngress); dec.Stream && !ok {
		return c.fail(errIngressCannotStream.Outcome())
	}

	if c.direct() && len(c.e.accounts.Templates(c.model)) == 0 {
		return c.fail(errNoTemplate.Outcome())
	}

	draft := &contract.Call{
		ID: c.id, Caller: *caller, Kind: env.Kind, Protocol: proto,
		Model: dec.Model, Stream: dec.Stream, Deadline: deadline, Session: dec.Session,
		Turn: dec.Turn, WithinTurn: dec.WithinTurn,
		DirectKey: c.direct(),
		Controls:  env.Controls, Body: body, IR: dec.IR,
	}
	draft.Pool = c.poolName(proto)
	c.call = draft

	if c.measures, v = kindCall(c, func(k contract.Kind) ([]contract.Measure, error) { return k.Measures(), nil }); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	estSite := hook.Site{Method: hook.KindCall, PluginID: c.kind.PluginID}
	est, err := hook.Do(c.g, estSite, func() (contract.Usage, error) { return c.kind.Impl.Estimate(c.scope.Ctx(), draft) })
	if v := c.g.Read(estSite, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	if verr := contract.ValidateUsage(c.measures, est); verr != nil {
		return c.fail(c.outcomeOf(c.kindBroke(c.scope.Stop(), "invalid estimate: "+verr.Error())))
	}
	final := *draft
	final.Estimate = est
	c.call = &final

	w, done := c.g.WrapReply(c.scope, c.replies, c.call, c.w)
	c.wr = c.g.NewWriter(c.scope, c.in, w, c.call, done, c.progress)

	c.meter = c.g.NewMeterSession(c.scope, c.set.Meter(), c.call)

	var cache *hook.Part[contract.Cache]
	if p, ok := c.set.Cache(); ok && !c.direct() {
		cache = &p
	}
	c.cache = c.g.NewCacheSession(c.scope, c.kind, cache, c.call,
		hook.CacheCall{Stream: c.own.stream, Bypass: c.own.cacheBypass})

	if reply, cached, hit := c.cache.Lookup(); hit {
		if o, done := c.replay(reply, cached); done {
			return o
		}
	}

	if c.own.stream {
		c.startKeepalive()
	}

	if o, ok := c.admitProject(); !ok {
		return c.fail(o)
	}

	if v := c.meter.Reserve(); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}

	return c.answer()
}

func (c *run) admitProject() (contract.Outcome, bool) {
	if c.project == "" || c.direct() {
		return contract.Outcome{}, true
	}
	timing := admission.Timing{Notify: c.projectNotice}
	p, err := c.e.gov.AdmitConfigured(c.scope.Ctx(), c.project, c.own.policy.OnFull == contract.FullWait, &timing)
	if err == nil {
		c.projectPermit = p
		return contract.Outcome{}, true
	}
	var rej *admission.Rejected
	if v, stopped := c.stopped(); stopped || !errors.As(err, &rej) {
		return c.outcomeOf(v), false
	}
	why := "its queue is full"
	if rej.Reason == admission.ReasonQueueWait {
		why = "the call waited past queue_wait"
	}
	return contract.Outcome{
		Kind: contract.OutcomeRefused, Status: http.StatusTooManyRequests, Code: "project_full", RetryAfter: rej.RetryAfter,
		Message: fmt.Sprintf("project %q is at its concurrency limit and %s", c.project, why),
	}, false
}

func (c *run) projectNotice(n admission.Notice) {
	if n.Begin {
		c.enterWait(contract.WaitProject, "", n.Start, time.Time{})
		return
	}
	c.recordWaitFor(contract.WaitProject, "", 0, n.Start, n.Wait)
}

func (c *run) poolScope(proto string) *account.Scope {
	if c.direct() {
		return nil
	}
	s := account.Scope{IDs: c.access.accounts}
	for name, to := range c.set.UpstreamProtocols() {
		if !translates(c.set, proto, to) {
			if s.Unreached == nil {
				s.Unreached = map[string]struct{}{}
			}
			s.Unreached[name] = struct{}{}
		}
	}
	if s.IDs == nil && s.Unreached == nil {
		return nil
	}
	return &s
}

func (c *run) poolName(proto string) string {
	if c.pool == nil {
		return ""
	}
	var parts []string
	if c.proj != nil && c.proj.allow != nil {
		parts = append(parts, "project/"+c.proj.name)
	}
	if c.pool.Unreached != nil {
		parts = append(parts, "protocol/"+proto)
	}
	if scope := c.access.poolSegment(); scope != "" {
		parts = append(parts, scope)
	}
	return strings.Join(parts, " ")
}

func (c *run) models(withFallback bool) []string {
	if !withFallback {
		return []string{c.model}
	}
	return append([]string{c.model}, c.opts.fallbacks(c.access, c.model)...)
}

func (c *run) unservedModel() (contract.Outcome, bool) {
	if c.e.accounts.ServesOrUndetermined(c.models(true), c.pool, lister(c.set), time.Now()) {
		return contract.Outcome{}, false
	}
	name := redact.Text(c.model, 256)
	c.e.count(EventModelNotFound)
	c.e.log.Info("the requested model has no account that serves it, nor has any of its fallback models; refused with 404",
		"call", c.id, "model", name)
	rejection := &contract.Reject{
		Status:  http.StatusNotFound,
		Code:    EventModelNotFound,
		Message: `model "` + name + `" is not served by this gateway`,
	}
	return rejection.Outcome(), true
}

func hasHeader(h http.Header, name string) bool {
	for k := range h {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return true
		}
	}
	return false
}

func pick[T any](parts []hook.Part[contract.Transform], get func(contract.Transform) T) []hook.Part[T] {
	var out []hook.Part[T]
	for _, p := range parts {
		if impl := get(p.Impl); any(impl) != nil {
			out = append(out, hook.Part[T]{PluginID: p.PluginID, Impl: impl})
		}
	}
	return out
}

func kindCall[T any](c *run, f func(contract.Kind) (T, error)) (T, hook.Verdict) {
	site := hook.Site{Method: hook.KindCall, PluginID: c.kind.PluginID}
	v, err := hook.Do(c.g, site, func() (T, error) { return f(c.kind.Impl) })
	return v, c.g.Read(site, c.stop(), err)
}

func (c *run) kindBroke(stop hook.Stop, what string) hook.Verdict {
	site := hook.Site{Method: hook.KindCall, PluginID: c.kind.PluginID}
	return c.g.Read(site, stop, &contract.InternalError{Message: "call kind", Err: errors.New(what)})
}

func (c *run) stop() hook.Stop {
	if c.scope == nil {
		return hook.Stop{}
	}
	return c.scope.Stop()
}
