package admin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	liveBeat      = 500 * time.Millisecond
	liveHeartbeat = 10 * time.Second
	liveWriteWait = 10 * time.Second
	liveStopWait  = time.Second

	recentBeats  = 20
	beatsASecond = int(time.Second / liveBeat)

	maxLiveFlows       = 200
	maxUserStreams     = 4
	maxGatewayStreams  = 32
	maxPersonalStreams = 128

	byeSessionEnded = "session_ended"
	byeShuttingDown = "shutting_down"
)

var (
	errLiveFull     = errors.New("too many live streams")
	errLiveStopping = errors.New("live streams are stopping")
)

type liveCounts struct {
	Queued     int `json:"queued"`
	Waiting    int `json:"waiting"`
	Attempting int `json:"attempting"`
	Streaming  int `json:"streaming"`
	Retrying   int `json:"retrying"`
}

type livePulse struct {
	Started      int `json:"started"`
	Released     int `json:"released"`
	Switched     int `json:"switched"`
	Ended        int `json:"ended"`
	Recovered    int `json:"recovered"`
	NotRecovered int `json:"not_recovered"`
}

type liveCell struct {
	liveCounts
	livePulse
}

func (c liveCell) pending() int { return c.Queued + c.Waiting + c.Attempting }

func (c liveCell) plus(o liveCell) liveCell {
	return liveCell{
		liveCounts{
			c.Queued + o.Queued, c.Waiting + o.Waiting, c.Attempting + o.Attempting,
			c.Streaming + o.Streaming, c.Retrying + o.Retrying,
		},
		livePulse{
			c.Started + o.Started, c.Released + o.Released, c.Switched + o.Switched,
			c.Ended + o.Ended, c.Recovered + o.Recovered, c.NotRecovered + o.NotRecovered,
		},
	}
}

type liveRecent struct {
	WindowS      int `json:"window_s"`
	Ended        int `json:"ended"`
	Recovered    int `json:"recovered"`
	NotRecovered int `json:"not_recovered"`
}

type liveOmitted struct {
	Flows int `json:"flows"`
	Calls int `json:"calls"`
}

type liveFrame[F any] struct {
	InFlight int `json:"in_flight"`
	liveCounts
	Pulse   livePulse   `json:"pulse"`
	Recent  liveRecent  `json:"recent"`
	Flows   []F         `json:"flows"`
	Omitted liveOmitted `json:"omitted"`
}

type liveFlowCounts struct {
	Queued     int `json:"queued,omitempty"`
	Waiting    int `json:"waiting,omitempty"`
	Attempting int `json:"attempting,omitempty"`
	Streaming  int `json:"streaming,omitempty"`
	Retrying   int `json:"retrying,omitempty"`
}

type liveFlowPulse struct {
	Started      int `json:"started,omitempty"`
	Released     int `json:"released,omitempty"`
	Switched     int `json:"switched,omitempty"`
	Ended        int `json:"ended,omitempty"`
	Recovered    int `json:"recovered,omitempty"`
	NotRecovered int `json:"not_recovered,omitempty"`
}

type liveFlow struct {
	Project *string `json:"project"`
	Model   *string `json:"model"`
	Account *string `json:"account"`
	liveFlowCounts
	Pulse liveFlowPulse `json:"pulse,omitzero"`
}

type myLiveFlow struct {
	Project *string `json:"project"`
	KeyID   string  `json:"key_id"`
	Model   *string `json:"model"`
	liveFlowCounts
	Pulse liveFlowPulse `json:"pulse,omitzero"`
}

func newLiveFlow(r engine.LiveRoute, c liveCell) liveFlow {
	return liveFlow{optional(r.Project), optional(r.Model), optional(r.Account), liveFlowCounts(c.liveCounts), liveFlowPulse(c.livePulse)}
}

func newMyLiveFlow(r engine.LiveRoute, c liveCell) myLiveFlow {
	return myLiveFlow{optional(r.Project), r.KeyID, optional(r.Model), liveFlowCounts(c.liveCounts), liveFlowPulse(c.livePulse)}
}

type liveView struct {
	since    time.Time
	watchers int
	counting bool
	slots    [recentBeats]livePulse
	slot     int
	covered  int
	cells    map[engine.LiveRoute]liveCell
}

func (v *liveView) merge(route engine.LiveRoute, cell liveCell) {
	if !v.counting {
		cell.livePulse = livePulse{}
	}
	if cell != (liveCell{}) {
		v.cells[route] = v.cells[route].plus(cell)
	}
}

func (v *liveView) recent(pulse livePulse, steps int) liveRecent {
	if v.counting {
		for range min(steps, recentBeats) {
			v.slot = (v.slot + 1) % recentBeats
			v.slots[v.slot] = livePulse{}
		}
		v.slots[v.slot] = pulse
		v.covered = min(v.covered+steps, recentBeats)
	}
	v.counting = true
	sum := liveRecent{WindowS: v.covered / beatsASecond}
	for _, p := range v.slots {
		sum.Ended += p.Ended
		sum.Recovered += p.Recovered
		sum.NotRecovered += p.NotRecovered
	}
	return sum
}

func encodeView[F any](v *liveView, steps int, flow func(engine.LiveRoute, liveCell) F) ([]byte, error) {
	var all liveCell
	routes := make([]engine.LiveRoute, 0, len(v.cells))
	for route, cell := range v.cells {
		all = all.plus(cell)
		routes = append(routes, route)
	}
	slices.SortFunc(routes, func(a, b engine.LiveRoute) int {
		return cmp.Or(
			cmp.Compare(v.cells[b].pending(), v.cells[a].pending()),
			strings.Compare(a.Project, b.Project), strings.Compare(a.KeyID, b.KeyID),
			strings.Compare(a.Model, b.Model), strings.Compare(a.Account, b.Account),
		)
	})
	frame := liveFrame[F]{
		InFlight: all.Waiting + all.Attempting, liveCounts: all.liveCounts, Pulse: all.livePulse,
		Recent: v.recent(all.livePulse, steps), Flows: make([]F, 0, min(len(routes), maxLiveFlows)),
	}
	for i, route := range routes {
		cell := v.cells[route]
		if i < maxLiveFlows {
			frame.Flows = append(frame.Flows, flow(route, cell))
			continue
		}
		frame.Omitted.Flows++
		frame.Omitted.Calls += cell.pending()
	}
	body, err := json.Marshal(frame)
	if err != nil {
		return nil, fmt.Errorf("encode live frame: %w", err)
	}
	return body, nil
}

type liveEvent struct {
	at   time.Time
	body []byte
}

type liveWatcher struct {
	userID string
	all    bool
	since  time.Time
	box    chan liveEvent
	hurry  func()
}

func (w *liveWatcher) offer(ev liveEvent) {
	select {
	case <-w.box:
	default:
	}
	select {
	case w.box <- ev:
	default:
	}
}

type liveStreams struct {
	mu       sync.Mutex
	stopped  chan struct{}
	round    chan struct{}
	watchers map[*liveWatcher]struct{}
	everyone int
	users    map[string]int
	all      *liveView
	mine     map[string]*liveView
}

func newLiveStreams() liveStreams {
	return liveStreams{
		stopped: make(chan struct{}), watchers: map[*liveWatcher]struct{}{},
		users: map[string]int{}, mine: map[string]*liveView{},
	}
}

func (s *liveStreams) stopping() bool {
	select {
	case <-s.stopped:
		return true
	default:
		return false
	}
}

func (s *liveStreams) endRound() {
	if s.round != nil {
		close(s.round)
		s.round = nil
	}
}

func (s *liveStreams) leave(w *liveWatcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.watchers, w)
	if s.users[w.userID]--; s.users[w.userID] == 0 {
		delete(s.users, w.userID)
	}
	if w.all {
		s.everyone--
	} else if v := s.mine[w.userID]; v.watchers > 1 {
		v.watchers--
	} else {
		delete(s.mine, w.userID)
	}
	if len(s.watchers) == 0 {
		s.endRound()
	}
}

func (h *Handler) StopStreams() {
	s := &h.live
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping() {
		return
	}
	close(s.stopped)
	s.endRound()
	for w := range s.watchers {
		w.hurry()
	}
}

func (h *Handler) joinStreams(userID string, all bool, hurry func()) (*liveWatcher, error) {
	s := &h.live
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping() {
		return nil, errLiveStopping
	}
	personal := len(s.watchers) - s.everyone
	if s.users[userID] >= maxUserStreams || all && s.everyone >= maxGatewayStreams || !all && personal >= maxPersonalStreams {
		return nil, errLiveFull
	}
	w := &liveWatcher{userID: userID, all: all, since: h.now(), box: make(chan liveEvent, 1), hurry: hurry}
	if s.round == nil {
		s.round = make(chan struct{})
		s.all = &liveView{}
		go h.sampleCalls(s.round, h.backend.WatchLive())
	}
	s.watchers[w] = struct{}{}
	s.users[userID]++
	if all {
		s.everyone++
		return w, nil
	}
	if s.mine[userID] == nil {
		s.mine[userID] = &liveView{since: w.since}
	}
	s.mine[userID].watchers++
	return w, nil
}

func nextBeat(now, last time.Time) time.Time {
	at := now.Add(now.Truncate(liveBeat).Add(liveBeat).Sub(now))
	if !last.IsZero() && at.Sub(last) < liveBeat/2 {
		at = at.Add(liveBeat)
	}
	return at
}

func (h *Handler) sampleCalls(round <-chan struct{}, watch engine.LiveWatch) {
	defer watch.Close()
	var last time.Time
	var before map[string]engine.LiveCall
	timer := time.NewTimer(liveBeat)
	defer timer.Stop()
	for {
		now := h.now()
		at := nextBeat(now, last)
		timer.Reset(at.Sub(now))
		select {
		case <-round:
			return
		case <-timer.C:
		}
		steps := 1
		if !last.IsZero() {
			steps = max(1, int(at.Sub(last).Round(liveBeat)/liveBeat))
		}
		shot := watch.Snapshot()
		h.publishBeat(round, at, steps, liveCells(shot, before))
		last = at
		before = make(map[string]engine.LiveCall, len(shot.Calls))
		for _, call := range shot.Calls {
			before[call.ID] = call
		}
	}
}

func liveCells(shot engine.LiveSnapshot, before map[string]engine.LiveCall) map[engine.LiveRoute]liveCell {
	cells := make(map[engine.LiveRoute]liveCell, len(shot.Calls)+len(shot.Ends))
	for _, call := range shot.Calls {
		old, known := before[call.ID]
		cells[call.LiveRoute] = cells[call.LiveRoute].plus(callCell(call, old, known))
	}
	for route, n := range shot.Ends {
		cells[route] = cells[route].plus(liveCell{livePulse: livePulse{Ended: n.Ended, Recovered: n.Recovered, NotRecovered: n.NotRecovered}})
	}
	return cells
}

func callCell(call, old engine.LiveCall, known bool) liveCell {
	var now liveCounts
	switch {
	case !isInFlight(call.Phase):
		now.Queued = 1
	case call.Phase == ledgerapi.PhaseAttempting:
		now.Attempting = 1
		if call.Released {
			now.Streaming = 1
		}
	default:
		now.Waiting = 1
	}
	if call.Failed > 0 && !call.Released {
		now.Retrying = 1
	}
	var since livePulse
	if !known {
		since.Started = 1
	}
	if call.Released && !old.Released {
		since.Released = 1
	}
	if call.Switches > old.Switches {
		since.Switched = 1
	}
	return liveCell{now, since}
}

func (h *Handler) publishBeat(round <-chan struct{}, at time.Time, steps int, cells map[engine.LiveRoute]liveCell) {
	owners := map[string]string{}
	for route := range cells {
		if _, known := owners[route.KeyID]; !known {
			key, _ := h.store.GetKey(route.KeyID)
			owners[route.KeyID] = key.OwnerID
		}
	}
	s := &h.live
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.round != round {
		return
	}
	s.all.cells = make(map[engine.LiveRoute]liveCell, len(cells))
	for _, v := range s.mine {
		v.cells = map[engine.LiveRoute]liveCell{}
	}
	for route, cell := range cells {
		owner := owners[route.KeyID]
		s.all.merge(engine.LiveRoute{Project: route.Project, Model: route.Model, Account: route.Account}, cell)
		if v := s.mine[owner]; v != nil {
			v.merge(engine.LiveRoute{Project: route.Project, KeyID: route.KeyID, Model: route.Model}, cell)
		}
	}
	bodies := map[string][]byte{}
	for userID, v := range s.mine {
		if v.since.Before(at) {
			bodies[userID] = h.liveBody(encodeView(v, steps, newMyLiveFlow))
		}
	}
	everyone := h.liveBody(encodeView(s.all, steps, newLiveFlow))
	for w := range s.watchers {
		body := everyone
		if !w.all {
			body = bodies[w.userID]
		}
		if body != nil && w.since.Before(at) {
			w.offer(liveEvent{at: at, body: body})
		}
	}
}

func (h *Handler) liveBody(body []byte, err error) []byte {
	if err != nil {
		h.count("internal_error")
		h.log.Error("live frame encoding failed")
	}
	return body
}

func (h *Handler) readLiveStream(w http.ResponseWriter, r *http.Request, args routeArgs) {
	h.streamCalls(w, r, args, true)
}

func (h *Handler) readMyLiveStream(w http.ResponseWriter, r *http.Request, args routeArgs) {
	h.streamCalls(w, r, args, false)
}

func (h *Handler) streamCalls(w http.ResponseWriter, r *http.Request, args routeArgs, all bool) {
	out := liveWriter{w: w, ctl: http.NewResponseController(w), stopping: h.live.stopping}
	me, err := h.joinStreams(args.who.user.ID, all, out.hurry)
	switch {
	case errors.Is(err, errLiveStopping):
		w.Header().Set("Retry-After", "5")
		writeError(w, 503, "live_unavailable")
		return
	case err != nil:
		w.Header().Set("Retry-After", "30")
		writeError(w, 429, "live_streams_full")
		return
	}
	defer h.live.leave(me)
	header := w.Header()
	header.Set("Content-Type", "text/event-stream; charset=utf-8")
	header.Set("X-Accel-Buffering", "no")
	header.Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	h.followCalls(r.Context(), out, me, args)
}

func (h *Handler) followCalls(ctx context.Context, out liveWriter, me *liveWatcher, args routeArgs) {
	if out.send([]byte("retry: 3000\n\n")) != nil {
		return
	}
	quiet := time.NewTimer(liveHeartbeat)
	defer quiet.Stop()
	var last []byte
	for {
		message := []byte(":\n\n")
		select {
		case <-ctx.Done():
			return
		case <-h.live.stopped:
			_ = out.send(liveBye(byeShuttingDown))
			return
		case ev := <-me.box:
			if bytes.Equal(ev.body, last) {
				continue
			}
			last, message = ev.body, ev.message()
		case <-quiet.C:
		}
		if !h.mayStillWatch(args) {
			_ = out.send(liveBye(byeSessionEnded))
			return
		}
		if out.send(message) != nil {
			return
		}
		quiet.Reset(liveHeartbeat)
	}
}

func (h *Handler) mayStillWatch(args routeArgs) bool {
	user, known := h.store.UserByID(args.who.user.ID)
	return known && h.verifyPrincipalState(args.who, user, nil, args.permission, h.now()) == nil
}

func (e liveEvent) message() []byte {
	return fmt.Appendf(nil, "event: frame\ndata: {\"snapshot_at\":%q,%s\n\n", snapshotTime(e.at), e.body[1:])
}

func liveBye(reason string) []byte {
	return fmt.Appendf(nil, "event: bye\ndata: {\"reason\":%q}\n\n", reason)
}

type liveWriter struct {
	w        http.ResponseWriter
	ctl      *http.ResponseController
	stopping func() bool
}

func (o liveWriter) hurry() { _ = o.ctl.SetWriteDeadline(time.Now().Add(liveStopWait)) }

func (o liveWriter) send(message []byte) error {
	if err := o.ctl.SetWriteDeadline(time.Now().Add(liveWriteWait)); err != nil {
		return fmt.Errorf("live stream deadline: %w", err)
	}
	if o.stopping() {
		o.hurry()
	}
	if _, err := o.w.Write(message); err != nil {
		return fmt.Errorf("live stream write: %w", err)
	}
	if err := o.ctl.Flush(); err != nil {
		return fmt.Errorf("live stream flush: %w", err)
	}
	return nil
}
