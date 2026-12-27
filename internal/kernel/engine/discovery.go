package engine

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	discoverySlots        = 4
	discoveryTimeout      = 15 * time.Second
	discoveryAbandonHold  = 60 * time.Second
	discoveryStopWait     = 10 * time.Second
	discoverySuccessEvery = 60 * time.Minute
	discoveryFailNoList   = time.Minute
	discoveryFailHasList  = 15 * time.Minute
	discoveryTick         = 200 * time.Millisecond

	CategoryTimeout         = "timeout"
	CategoryInternal        = "internal"
	CategoryConnection      = "connection"
	CategoryRedirect        = "redirect"
	CategoryHTTPStatus      = "http_status"
	CategoryInvalidResponse = "invalid_response"
	CategoryEmpty           = "empty"
	CategoryNoValidNames    = "no_valid_names"

	DiscoveryDiscardedAccountGone   = "account_not_found"
	DiscoveryDiscardedIdentityMoved = "generation_changed"
	DiscoveryDiscardedShuttingDown  = "discovery_unavailable"
)

var (
	ErrDiscoveryUnavailable = errors.New("model discovery is unavailable: the process is shutting down")
	ErrDiscoveryUnsupported = errors.New("the adapter of the account cannot list models")
	ErrDiscoveryInProgress  = errors.New("a model list pull of the account is still running after it was abandoned")
)

type discoveryState struct {
	identity string
	factor   float64
	warnKey  string
}

type discoveryJob struct {
	view      account.DiscoveryAccount
	started   time.Time
	deadline  time.Time
	endedAt   time.Time
	cancel    context.CancelFunc
	abandoned bool
	done      bool
	manual    bool
	slotHeld  bool
	held      bool
	settled   chan struct{}
	outcome   RefreshOutcome
}

type discoveryResult struct {
	job   *discoveryJob
	names []contract.ListedModel
	err   error
	ended time.Time
}

type RefreshOutcome struct {
	Result    string
	Discarded string
	Discovery *account.DiscoveryStatus
}

type ModelDiscovery struct {
	e       *Engine
	stop    chan struct{}
	done    chan struct{}
	results chan discoveryResult

	mu       sync.Mutex
	stopping bool
	states   map[string]*discoveryState
	active   map[string]*discoveryJob
	bg       int
	writers  *listWriters
}

type accountWriter struct {
	id      string
	dirty   bool
	running bool
}

type listWriters struct {
	mu     sync.Mutex
	cond   sync.Cond
	byID   map[string]*accountWriter
	live   int
	closed bool
	apply  account.ListSink
	read   func(string) (account.ListState, bool)
}

func newListWriters() *listWriters {
	w := &listWriters{byID: map[string]*accountWriter{}}
	w.cond.L = &w.mu
	return w
}

func (w *listWriters) mark(id string) {
	w.mu.Lock()
	a := w.byID[id]
	if a == nil {
		a = &accountWriter{id: id}
		w.byID[id] = a
	}
	a.dirty = true
	w.startLocked(a)
	for w.closed && (a.running || a.dirty) {
		w.cond.Wait()
	}
	w.mu.Unlock()
}

func (w *listWriters) startLocked(a *accountWriter) {
	if a.running {
		return
	}
	a.running = true
	w.live++
	go w.run(a)
}

func (w *listWriters) run(a *accountWriter) {
	for {
		w.mu.Lock()
		if !a.dirty {
			a.running = false
			delete(w.byID, a.id)
			w.live--
			w.cond.Broadcast()
			w.mu.Unlock()
			return
		}
		a.dirty = false
		w.mu.Unlock()
		w.align(a.id)
	}
}

func (w *listWriters) align(id string) {
	if w.apply == nil || w.read == nil {
		return
	}
	state, ok := w.read(id)
	if !ok {
		return
	}
	w.applyState(id, state)
	for {
		next, ok := w.read(id)
		if !ok || next.Same(state) {
			return
		}
		state = next
		w.applyState(id, state)
	}
}

func (w *listWriters) applyState(id string, state account.ListState) {
	if len(state.Names) == 0 {
		w.apply(id, state.Identity, nil, time.Time{})
		return
	}
	w.apply(id, state.Identity, state.Names, state.FetchedAt)
}

func (w *listWriters) drain() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	for {
		idle := w.live == 0
		for _, a := range w.byID {
			if a.dirty {
				idle = false
				w.startLocked(a)
			}
		}
		if idle {
			return
		}
		w.cond.Wait()
	}
}

func (e *Engine) StartModelDiscovery(ctx context.Context) *ModelDiscovery {
	d := &ModelDiscovery{
		e: e, stop: make(chan struct{}), done: make(chan struct{}),
		results: make(chan discoveryResult),
		states:  map[string]*discoveryState{}, active: map[string]*discoveryJob{},
		writers: newListWriters(),
	}
	d.writers.apply = e.accounts.ListSink()
	d.writers.read = e.accounts.ListState
	e.accounts.SetListSink(func(id, _ string, _ []string, _ time.Time) { d.writers.mark(id) })
	go d.run(context.WithoutCancel(ctx))
	return d
}

func (d *ModelDiscovery) Stop() { <-d.StopDispatch() }

func (d *ModelDiscovery) DrainListWrites() { d.writers.drain() }

func (d *ModelDiscovery) StopDispatch() <-chan struct{} {
	d.mu.Lock()
	if !d.stopping {
		d.stopping = true
		close(d.stop)
	}
	d.mu.Unlock()
	return d.done
}

func (d *ModelDiscovery) stateLocked(id, identity string) *discoveryState {
	s := d.states[id]
	if s == nil || s.identity != identity {
		s = &discoveryState{identity: identity}
		d.states[id] = s
	}
	return s
}

func (d *ModelDiscovery) dueLocked(v account.DiscoveryAccount, now time.Time) (class int, due bool) {
	if v.Ended == 0 {
		return 1, true
	}
	if !v.AutoModels {
		return 0, false
	}
	s := d.stateLocked(v.Account.ID, v.Identity)
	var wait time.Duration
	switch {
	case v.LastError == "":
		if s.factor == 0 {
			s.factor = 0.9 + rand.Float64()*0.2 //nolint:gosec
		}
		wait = time.Duration(float64(discoverySuccessEvery) * s.factor)
	case !v.HasGood:
		wait = discoveryFailNoList
	default:
		wait = discoveryFailHasList
	}
	return 2, !now.Before(v.AttemptedAt.Add(wait))
}

func (d *ModelDiscovery) run(ctx context.Context) {
	defer close(d.done)
	tick := time.NewTicker(discoveryTick)
	defer tick.Stop()
	d.dispatch(ctx)
	for {
		select {
		case <-d.stop:
			d.shutdown()
			return
		case r := <-d.results:
			d.complete(r)
		case <-tick.C:
		}
		d.drain(d.complete)
		d.reap()
		d.dispatch(ctx)
	}
}

func (d *ModelDiscovery) drain(handle func(discoveryResult)) {
	for {
		select {
		case r := <-d.results:
			handle(r)
		default:
			return
		}
	}
}

func (d *ModelDiscovery) snapshot() (*pluginrt.Set, Options, []account.DiscoveryAccount, func()) {
	e := d.e
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := *e.opts.Load()
	views := e.accounts.DiscoveryAccounts()
	e.publishMu.RUnlock()
	return set, opts, views, release
}

func (d *ModelDiscovery) dispatch(ctx context.Context) {
	d.mu.Lock()
	if d.stopping {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()

	set, _, views, release := d.snapshot()
	lists := lister(set)
	release()

	present := make(map[string]struct{}, len(views))
	for _, v := range views {
		present[v.Account.ID] = struct{}{}
	}
	now := time.Now()
	d.mu.Lock()
	for id := range d.states {
		if _, ok := present[id]; !ok {
			delete(d.states, id)
		}
	}
	var first, second []string
	for _, v := range views {
		if v.CredentialLocked {
			continue
		}
		if _, busy := d.active[v.Account.ID]; busy {
			continue
		}
		if !lists(v.Account.Adapter) {
			continue
		}
		class, due := d.dueLocked(v, now)
		switch {
		case !due:
		case class == 1:
			first = append(first, v.Account.ID)
		default:
			second = append(second, v.Account.ID)
		}
	}
	order := append(first, second...)
	slots := discoverySlots - d.bg
	d.mu.Unlock()

	for _, id := range order {
		if slots <= 0 {
			break
		}
		if d.tryStart(ctx, id, false, true) != nil {
			slots--
		}
	}
}

func (d *ModelDiscovery) newJob(ctx context.Context, id string, manual bool) (*discoveryJob, func(), func()) {
	e := d.e
	set, opts, views, release := d.snapshot()
	var v account.DiscoveryAccount
	found := false
	for _, c := range views {
		if c.Account.ID == id {
			v, found = c, true
			break
		}
	}
	if !found || (!manual && v.CredentialLocked) {
		release()
		return nil, nil, nil
	}
	up, ok := set.Upstream(v.Account.Adapter)
	if !ok {
		release()
		return nil, nil, nil
	}
	lister, ok := up.Impl.(contract.ModelLister)
	if !ok {
		release()
		return nil, nil, nil
	}
	acct := v.Account
	if acct.Proxy == "" {
		acct.Proxy = opts.Proxy
	}
	site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
	jctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	end, _ := jctx.Deadline()
	job := &discoveryJob{view: v, started: time.Now(), deadline: end, cancel: cancel, manual: manual, settled: make(chan struct{})}
	launch := func() {
		go func() {
			names, err := hook.Do(e.g, site, func() ([]contract.ListedModel, error) { return lister.ListModels(jctx, acct) })
			r := discoveryResult{job: job, names: names, err: err, ended: time.Now()}
			d.mu.Lock()
			job.endedAt = r.ended
			d.mu.Unlock()
			release()
			select {
			case d.results <- r:
			case <-d.done:
				d.lateResult(job)
			}
		}()
	}
	abort := func() {
		cancel()
		release()
	}
	return job, launch, abort
}

func (d *ModelDiscovery) lateResult(job *discoveryJob) {
	d.discard(job, "the pull returned after the scheduler stopped", DiscoveryDiscardedShuttingDown)
}

func (d *ModelDiscovery) tryStart(ctx context.Context, id string, manual, slot bool) *discoveryJob {
	job, launch, abort := d.newJob(ctx, id, manual)
	if job == nil {
		return nil
	}
	d.mu.Lock()
	if d.stopping {
		d.mu.Unlock()
		abort()
		return nil
	}
	if _, busy := d.active[id]; busy {
		d.mu.Unlock()
		abort()
		return nil
	}
	if slot && d.bg >= discoverySlots {
		d.mu.Unlock()
		abort()
		return nil
	}
	d.active[id] = job
	job.held = true
	if slot {
		job.slotHeld = true
		d.bg++
	}
	d.mu.Unlock()
	launch()
	return job
}

func (d *ModelDiscovery) reap() {
	now := time.Now()
	var timedOut, released []*discoveryJob
	d.mu.Lock()
	for id, job := range d.active {
		if !job.abandoned && job.endedAt.IsZero() && !now.Before(job.deadline) {
			job.abandoned = true
			timedOut = append(timedOut, job)
		}
		if job.abandoned && now.Sub(job.started) >= discoveryAbandonHold {
			delete(d.active, id)
			job.held = false
			if job.slotHeld {
				job.slotHeld = false
				d.bg--
			}
			released = append(released, job)
		}
	}
	d.mu.Unlock()
	for _, job := range timedOut {
		job.cancel()
		d.timeout(job)
	}
	for _, job := range released {
		d.e.count(EventModelDiscoveryAbandoned)
		d.e.log.Warn("an abandoned model list pull still holds its slot after sixty seconds; the slot is released and its result will be discarded",
			"account", job.view.Account.ID, "adapter", job.view.Account.Adapter)
	}
}

func (d *ModelDiscovery) settle(job *discoveryJob, outcome RefreshOutcome) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if job.done {
		return
	}
	job.outcome = outcome
	job.done = true
	close(job.settled)
}

func (d *ModelDiscovery) release(job *discoveryJob) {
	d.mu.Lock()
	if job.held {
		if cur, ok := d.active[job.view.Account.ID]; ok && cur == job {
			delete(d.active, job.view.Account.ID)
		}
		job.held = false
	}
	if job.slotHeld {
		job.slotHeld = false
		d.bg--
	}
	d.mu.Unlock()
}

func (d *ModelDiscovery) complete(r discoveryResult) {
	job := r.job
	d.release(job)
	if !job.abandoned && !r.ended.Before(job.deadline) {
		job.abandoned = true
		d.timeout(job)
	}
	if job.abandoned {
		d.discard(job, "the pull returned after it was abandoned", "")
		return
	}
	if r.err != nil {
		category, status := classifyListError(r.err)
		d.end(job, r.ended, category, status, r.err)
		return
	}
	names := make([]string, 0, len(r.names))
	for _, m := range r.names {
		names = append(names, m.Name)
	}
	if len(names) == 0 {
		d.end(job, r.ended, CategoryEmpty, 0, nil)
		return
	}
	if len(names) > account.MaxListedNames {
		d.end(job, r.ended, CategoryInvalidResponse, 0, nil)
		return
	}
	kept, dropped := account.ValidateNames(names)
	if dropped > 0 {
		d.e.g.Add(hook.Key{Slot: SlotEngine, Event: "model_discovery_names_dropped"}, uint64(dropped))
		d.e.log.Debug("model list items dropped", "account", job.view.Account.ID, "dropped", dropped)
	}
	switch {
	case len(kept) == 0:
		d.end(job, r.ended, CategoryNoValidNames, 0, nil)
		return
	case len(kept) > account.MaxListedNames:
		d.end(job, r.ended, CategoryInvalidResponse, 0, nil)
		return
	}
	target := d.e.changeTarget(nil, contract.CauseDiscovery, "", 0)
	change, err := d.e.accounts.SetGoodList(job.view.Account.ID, job.view.Identity, kept, r.ended, &target)
	switch {
	case errors.Is(err, account.ErrUnknownAccount):
		d.discard(job, "the account was removed while the pull ran", DiscoveryDiscardedAccountGone)
		return
	case errors.Is(err, account.ErrStaleListIdentity), errors.Is(err, account.ErrTemplateAccount):
		d.discard(job, "the list identity of the account changed while the pull ran", DiscoveryDiscardedIdentityMoved)
		return
	case err != nil:
		d.end(job, r.ended, CategoryInvalidResponse, 0, err)
		return
	}
	d.mu.Lock()
	d.stateLocked(job.view.Account.ID, job.view.Identity).warnKey = ""
	d.stateLocked(job.view.Account.ID, job.view.Identity).factor = 0
	d.mu.Unlock()
	d.e.count(EventModelDiscoverySucceeded)
	d.e.log.Debug("model list applied", "account", job.view.Account.ID, "adapter", job.view.Account.Adapter, "models", len(kept))
	d.afterChange(job, change)
	d.settle(job, RefreshOutcome{Result: "succeeded", Discovery: d.status(job.view.Account.ID)})
}

func (d *ModelDiscovery) status(id string) *account.DiscoveryStatus {
	for _, s := range d.e.accounts.AdminStatuses() {
		if s.ID == id {
			return s.Discovery
		}
	}
	return nil
}

func (d *ModelDiscovery) afterChange(job *discoveryJob, change account.ListChange) {
	e := d.e
	if change.Dropped > 0 {
		e.log.Warn("model list names dropped: their model key equals an earlier name of the same list",
			"account", job.view.Account.ID, "dropped", change.Dropped)
	}
	if len(change.Shadows) > 0 {
		written := make([]string, 0, len(change.Shadows))
		listed := make([]string, 0, len(change.Shadows))
		for _, s := range change.Shadows {
			written = append(written, s.Written)
			listed = append(listed, s.Listed)
		}
		e.log.Warn("model list names differ only in case from a written model name; the written name is what the upstream gets",
			"account", job.view.Account.ID, "written", written, "listed", listed)
	}
	if change.Added == 0 && change.Removed == 0 {
		return
	}
	e.log.Info("the set of models the account serves changed with its model list",
		"account", job.view.Account.ID, "added", change.Added, "removed", change.Removed)
	warnUnservedModels(e.log, *e.opts.Load(), e.accounts.ServedKeys(), e.count)
}

func (d *ModelDiscovery) timeout(job *discoveryJob) {
	d.end(job, job.deadline, CategoryTimeout, 0, context.DeadlineExceeded)
}

func (d *ModelDiscovery) end(job *discoveryJob, at time.Time, category string, status int, err error) {
	if currentErr := d.e.accounts.RecordDiscoveryEnd(job.view.Account.ID, job.view.Identity, at, category, status); currentErr != nil {
		code := DiscoveryDiscardedIdentityMoved
		if errors.Is(currentErr, account.ErrUnknownAccount) {
			code = DiscoveryDiscardedAccountGone
		}
		d.discard(job, "the account was removed or its list identity changed while the pull ran", code)
		return
	}
	d.logFailure(job, category, status, err)
	d.settle(job, RefreshOutcome{Result: "failed", Discovery: d.status(job.view.Account.ID)})
}

func (d *ModelDiscovery) logFailure(job *discoveryJob, category string, status int, err error) {
	e := d.e
	e.count(EventModelDiscoveryFailed)
	key := category + "/" + strconv.Itoa(status)
	d.mu.Lock()
	s := d.stateLocked(job.view.Account.ID, job.view.Identity)
	first := s.warnKey != key
	s.warnKey = key
	d.mu.Unlock()
	fields := []any{"account", job.view.Account.ID, "adapter", job.view.Account.Adapter, "category", category, "status", status, "err", listErrorText(err)}
	if first {
		e.log.Warn("model discovery failed", fields...)
		return
	}
	var f *contract.Failure
	if errors.As(err, &f) && f.Err != nil {
		fields = append(fields, "cause", f.Err)
	}
	e.log.Debug("model discovery failed", fields...)
}

func (d *ModelDiscovery) discard(job *discoveryJob, reason, code string) {
	d.e.count(EventModelDiscoveryDiscarded)
	d.e.log.Info("model discovery result discarded", "account", job.view.Account.ID, "adapter", job.view.Account.Adapter, "reason", reason)
	d.settle(job, RefreshOutcome{Discarded: code})
}

func (d *ModelDiscovery) shutdown() {
	defer d.writers.drain()
	d.mu.Lock()
	pending := map[*discoveryJob]struct{}{}
	for _, job := range d.active {
		job.cancel()
		if !job.abandoned {
			pending[job] = struct{}{}
		}
	}
	d.mu.Unlock()
	until := time.Now().Add(discoveryStopWait)
	timer := time.NewTimer(discoveryStopWait)
	defer timer.Stop()
	handle := func(r discoveryResult) {
		_, waiting := pending[r.job]
		delete(pending, r.job)
		switch {
		case !waiting:
			d.complete(r)
		case !r.ended.Before(until):
			d.release(r.job)
			d.stopTimeout(r.job)
			d.discard(r.job, "the pull returned after the shutdown wait", DiscoveryDiscardedShuttingDown)
		case !r.job.abandoned && r.ended.Before(r.job.deadline) && errors.Is(r.err, context.Canceled):
			d.release(r.job)
			d.discard(r.job, "the pull was canceled by shutdown", DiscoveryDiscardedShuttingDown)
		default:
			d.complete(r)
		}
	}
	for len(pending) > 0 {
		select {
		case r := <-d.results:
			handle(r)
		case <-timer.C:
			d.drain(handle)
			for job := range pending {
				d.release(job)
				d.stopTimeout(job)
				d.settle(job, RefreshOutcome{Discarded: DiscoveryDiscardedShuttingDown})
			}
			return
		}
	}
}

func (d *ModelDiscovery) stopTimeout(job *discoveryJob) {
	d.e.count(EventModelDiscoveryStopTimeout)
	d.e.log.Warn("model discovery did not stop within ten seconds; its late result will be discarded",
		"account", job.view.Account.ID, "adapter", job.view.Account.Adapter)
}

func (d *ModelDiscovery) refreshCheck(id string) error {
	e := d.e
	e.publishMu.RLock()
	defer e.publishMu.RUnlock()
	a, err := e.accounts.AdminAccount(id)
	if err != nil {
		return fmt.Errorf("refresh the model list of account %q: %w", id, err)
	}
	set, release := e.rt.Acquire()
	defer release()
	if !lister(set)(a.Account.Adapter) {
		return ErrDiscoveryUnsupported
	}
	return nil
}

func (d *ModelDiscovery) Refresh(ctx context.Context, id string) (RefreshOutcome, error) {
	for {
		if err := d.refreshCheck(id); err != nil {
			return RefreshOutcome{}, err
		}
		d.mu.Lock()
		if d.stopping {
			d.mu.Unlock()
			return RefreshOutcome{}, ErrDiscoveryUnavailable
		}
		if job, busy := d.active[id]; busy {
			abandoned := job.abandoned
			d.mu.Unlock()
			if abandoned {
				return RefreshOutcome{}, ErrDiscoveryInProgress
			}
			return d.await(ctx, job)
		}
		d.mu.Unlock()
		if job := d.tryStart(context.WithoutCancel(ctx), id, true, false); job != nil {
			return d.await(ctx, job)
		}
	}
}

func (d *ModelDiscovery) await(ctx context.Context, job *discoveryJob) (RefreshOutcome, error) {
	select {
	case <-job.settled:
		return job.outcome, nil
	case <-d.done:
		select {
		case <-job.settled:
			return job.outcome, nil
		default:
			return RefreshOutcome{}, ErrDiscoveryUnavailable
		}
	case <-ctx.Done():
		return RefreshOutcome{}, fmt.Errorf("wait for the model list pull of the account: %w", ctx.Err())
	}
}

func lister(set *pluginrt.Set) func(adapter string) bool {
	return func(adapter string) bool {
		up, ok := set.Upstream(adapter)
		if !ok {
			return false
		}
		_, ok = up.Impl.(contract.ModelLister)
		return ok
	}
}

func classifyListError(err error) (string, int) {
	var internal *contract.InternalError
	if errors.As(err, &internal) {
		return CategoryInternal, 0
	}
	var f *contract.Failure
	if errors.As(err, &f) {
		switch {
		case f.Status == 0:
			return CategoryConnection, 0
		case f.Status >= 300 && f.Status < 400:
			return CategoryRedirect, f.Status
		default:
			return CategoryHTTPStatus, f.Status
		}
	}
	return CategoryInvalidResponse, 0
}

func listErrorText(err error) string {
	if err == nil {
		return ""
	}
	var f *contract.Failure
	if errors.As(err, &f) {
		if len(f.Raw) > 0 {
			return string(f.Raw)
		}
		return f.Message
	}
	return err.Error()
}
