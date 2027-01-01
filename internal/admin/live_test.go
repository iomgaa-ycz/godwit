package admin

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	liveRoute   = "live/stream"
	myLiveRoute = "my/live/stream"
)

func inPhase(phase ledgerapi.Phase) func(*engine.LiveCall) {
	return func(c *engine.LiveCall) { c.Phase = phase }
}

func released(c *engine.LiveCall) { c.Released = true }

func retried(failed, switches int) func(*engine.LiveCall) {
	return func(c *engine.LiveCall) { c.Failed, c.Switches = failed, switches }
}

func streamSchema(t *testing.T, doc map[string]any, key string) *jsonschema.Schema {
	t.Helper()
	method, path, _ := strings.Cut(key, " ")
	answer := doc["paths"].(map[string]any)[path].(map[string]any)[method].(map[string]any)["responses"].(map[string]any)["200"]
	schema := answer.(map[string]any)["content"].(map[string]any)["text/event-stream"].(map[string]any)["schema"]
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource("urn:godwit:live", map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "components": doc["components"], "allOf": []any{schema}}); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile("urn:godwit:live")
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func wantNumbers(t *testing.T, got any, want string) {
	t.Helper()
	m := got.(map[string]any)
	for _, pair := range strings.Fields(want) {
		name, number, _ := strings.Cut(pair, "=")
		value, present := m[name]
		if !present {
			value = 0.0
		}
		if fmt.Sprint(value) != number {
			t.Fatalf("%s is %v, want %s in %v", name, value, number, got)
		}
	}
}

func TestEveryEventStreamSendsWhatTheContractDescribes(t *testing.T) {
	doc := contractDocument(t)
	for _, key := range eventStreamRoutes {
		t.Run(key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, schema := newLiveWorld(t), streamSchema(t, doc, key)
				if _, _, err := w.h.store.CreateKey(userNamed(t, w.h, "admin").ID, "admin-key", store.KeyAccess{}, store.KeyCatalog{}, store.AuditActor{}, w.h.now()); err != nil {
					t.Fatal(err)
				}
				route := w.route("admin-key", "shared", "m", "std-1")
				bare := engine.LiveRoute{KeyID: route.KeyID}
				w.script.put("1", route, released)
				w.script.put("2", route, retried(1, 1))
				w.script.put("3", bare, inPhase(ledgerapi.PhaseQueued))
				w.script.put("4", bare, inPhase(ledgerapi.PhaseWaiting), retried(2, 0))
				time.Sleep(130 * time.Millisecond)
				tail := w.watch("admin", strings.TrimPrefix(key, "get "+routePrefix))
				if h := tail.Header(); h.Get("Content-Type") != "text/event-stream; charset=utf-8" || h.Get("Cache-Control") != "no-store" || h.Get("X-Accel-Buffering") != "no" || h.Get("Content-Encoding") != "" {
					t.Fatalf("headers %v", h)
				}
				got := tail.after(1200 * time.Millisecond)
				w.script.end("1", engine.LiveEnds{Ended: 1})
				w.script.end("2", engine.LiveEnds{Ended: 1, Recovered: 1})
				got = append(got, tail.after(12*time.Second)...)
				w.h.StopStreams()
				got = append(got, tail.after(time.Second)...)
				if got[0].event != "retry" || got[0].data != "3000" || tail.closedAt().IsZero() {
					t.Fatalf("%+v", got[0])
				}
				if bye := got[len(got)-1]; bye.event != "bye" || bye.data != `{"reason":"shutting_down"}` {
					t.Fatalf("%+v", bye)
				}
				for _, m := range got[1:] {
					if m.event == ":" {
						continue
					}
					frame := m.decode(t)
					if err := schema.Validate(frame); err != nil {
						t.Fatalf("%s: %v", m.data, err)
					}
					if m.event == "frame" && (frame["snapshot_at"] != snapshotTime(m.at) || m.at.Nanosecond()%int(liveBeat) != 0) {
						t.Fatalf("a beat of %v arrived at %v", frame["snapshot_at"], m.at)
					}
				}
				first := got[1].decode(t)
				wantNumbers(t, first, "in_flight=3 queued=1 waiting=1 attempting=2 streaming=1 retrying=2")
				wantNumbers(t, first["pulse"], "started=0 released=0 switched=0 ended=0 recovered=0 not_recovered=0")
				wantNumbers(t, got[2].decode(t)["pulse"], "started=0 released=0 switched=0")
				flows := first["flows"].([]any)
				if len(flows) != 2 || flows[0].(map[string]any)["project"] != nil || flows[1].(map[string]any)["model"] != "m" {
					t.Fatalf("flows %v", flows)
				}
				wantNumbers(t, flows[0], "queued=1 waiting=1 attempting=0 streaming=0 retrying=1")
				if _, zero := flows[0].(map[string]any)["attempting"]; zero || strings.Contains(got[1].data, `"pulse":{}`) {
					t.Fatalf("a flow lists zero counts: %s", got[1].data)
				}
			})
		})
	}
}

func TestLiveFramesAreSentOnlyOnChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		time.Sleep(300 * time.Millisecond)
		start := time.Now()
		tail := w.watch("admin", liveRoute)
		var seen []string
		for _, m := range tail.after(45 * time.Second) {
			text := fmt.Sprintf("%s@%v", m.event, m.at.Sub(start))
			if m.event == "frame" {
				text += fmt.Sprintf("=%v", m.decode(t)["recent"].(map[string]any)["window_s"])
			}
			seen = append(seen, text)
		}
		want := []string{"retry@0s"}
		for s := range 11 {
			want = append(want, fmt.Sprintf("frame@%v=%d", 200*time.Millisecond+time.Duration(s)*time.Second, s))
		}
		want = append(want, ":@20.2s", ":@30.2s", ":@40.2s")
		if !slices.Equal(seen, want) {
			t.Fatalf("got %v\nwant %v", seen, want)
		}
		w.script.put("1", w.route("laptop", "shared", "m", "std-1"))
		wantNumbers(t, tail.frame(500*time.Millisecond), "in_flight=1")
		tail.hangUp()
		synctest.Wait()
		if n := w.script.watches(); n != 0 {
			t.Fatalf("%d samplings go on with nobody watching", n)
		}
	})
}

func TestLivePulseAndRecentCountWhatHappened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		route := w.route("laptop", "shared", "m", "std-1")
		w.script.put("1", route)
		tail := w.watch("admin", liveRoute)
		wantNumbers(t, tail.frame(600 * time.Millisecond)["pulse"], "started=0")
		w.script.put("2", route)
		w.script.put("3", route)
		w.script.end("3", engine.LiveEnds{Ended: 1, NotRecovered: 1})
		frame := tail.frame(500 * time.Millisecond)
		wantNumbers(t, frame["pulse"], "started=1 released=0 switched=0 ended=1 recovered=0 not_recovered=1")
		w.script.put("1", route, released)
		other := route
		other.Account = "vip-1"
		w.script.put("2", other, retried(1, 1))
		frame = tail.frame(500 * time.Millisecond)
		wantNumbers(t, frame["pulse"], "started=0 released=1 switched=1 ended=0")
		wantNumbers(t, frame, "attempting=2 streaming=1 retrying=1")
		if flows := frame["flows"].([]any); len(flows) != 2 {
			t.Fatalf("%v", flows)
		}
		w.script.end("1", engine.LiveEnds{Ended: 1})
		w.script.put("2", other, retried(1, 1), released)
		wantNumbers(t, tail.frame(500*time.Millisecond), "attempting=1 streaming=1 retrying=0")
		w.script.end("2", engine.LiveEnds{Ended: 1, Recovered: 1})
		frame = tail.frame(500 * time.Millisecond)
		wantNumbers(t, frame["recent"], "window_s=2 ended=3 recovered=1 not_recovered=1")
		wantNumbers(t, frame["flows"].([]any)[0].(map[string]any)["pulse"], "ended=1 recovered=1")
		wantNumbers(t, tail.frame(8 * time.Second)["recent"], "window_s=10 ended=3 recovered=1 not_recovered=1")
		wantNumbers(t, tail.frame(time.Second)["recent"], "window_s=10 ended=2 recovered=1 not_recovered=0")
		wantNumbers(t, tail.frame(time.Second)["recent"], "window_s=10 ended=0 recovered=0 not_recovered=0")
		late := w.watch("admin", liveRoute)
		wantNumbers(t, late.frame(600 * time.Millisecond)["recent"], "window_s=10")
	})
}

func TestLiveFlowsBeyondTheLimitAreSummedUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		for i := range 230 {
			w.script.put(fmt.Sprint(i), w.route("laptop", fmt.Sprintf("p%03d", i), "m", "std-1"))
		}
		for name, hidden := range map[string][]string{"admin": {liveRoute, "ci", "std-1"}, "alice": {myLiveRoute, "laptop", "own-1"}} {
			for i := 1; i < 230; i += 2 {
				w.script.put(fmt.Sprint(i, " again"), w.route(hidden[1], fmt.Sprintf("p%03d", i), "m", hidden[2]))
			}
			frame := w.watch(name, hidden[0]).frame(600 * time.Millisecond)
			flows := frame["flows"].([]any)
			if len(flows) != maxLiveFlows || flows[0].(map[string]any)["project"] != "p001" || flows[115].(map[string]any)["project"] != "p000" {
				t.Fatalf("%d flows starting with %v", len(flows), flows[0])
			}
			wantNumbers(t, frame, "in_flight=345")
			wantNumbers(t, frame["omitted"], "flows=30 calls=30")
		}
	})
}

func TestLiveStreamsAreLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		admin := signedIn(t, w.h, "admin")
		var tails []*liveTail
		for i := range maxUserStreams {
			tails = append(tails, w.watch("admin", []string{liveRoute, myLiveRoute}[i%2]))
		}
		for _, route := range []string{liveRoute, myLiveRoute} {
			res := admin.send("GET", route, "")
			wantCode(t, res, 429, "live_streams_full")
			if res.Header().Get("Retry-After") != "30" {
				t.Fatalf("headers %v", res.Header())
			}
		}
		w.watch("alice", myLiveRoute)
		tails[0].hangUp()
		synctest.Wait()
		w.watch("admin", myLiveRoute)
		wantCode(t, admin.send("GET", liveRoute, ""), 429, "live_streams_full")
	})
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		for all, limit := range map[bool]int{true: maxGatewayStreams, false: maxPersonalStreams} {
			for i := range limit + 1 {
				if _, err := h.joinStreams(fmt.Sprint(all, i), all, func() {}); (err != nil) != (i == limit) {
					t.Fatalf("stream %d of %d: %v", i+1, limit, err)
				}
			}
		}
	})
}

func TestLiveStreamEndsWithTheSession(t *testing.T) {
	for _, how := range []string{"signed out", "expired", "disabled", "another role", "another password"} {
		for _, busy := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s busy=%v", how, busy), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newLiveWorld(t)
					route, limit := w.route("laptop", "shared", "m", "std-1"), 10*time.Second
					tail, other := w.watch("alice", myLiveRoute), w.watch("bob", myLiveRoute)
					tail.after(15 * time.Second)
					alice, by := userNamed(t, w.h, "alice"), store.AuditActor{UserID: userNamed(t, w.h, "admin").ID, AuthMethod: store.AuthSession}
					var err error
					switch how {
					case "signed out":
						w.h.sessions.remove(tail.token)
					case "expired":
						w.h.sessions.mu.Lock()
						w.h.sessions.entries[tail.token].expires = time.Now()
						w.h.sessions.mu.Unlock()
					case "disabled":
						_, err = w.h.store.DisableUser(alice.ID, by, time.Now())
					case "another role":
						_, err = w.h.store.SetUserRole(alice.ID, store.RoleAdmin, by, time.Now())
					case "another password":
						by.UserID = alice.ID
						_, err = w.h.store.ChangeOwnPasswordWithHash(alice.ID, alice.PasswordHash, by, time.Now())
					}
					if err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					if busy {
						w.script.put("1", route)
						limit = time.Second
					}
					got := tail.after(limit)
					if len(got) != 1 || got[0].event != "bye" || got[0].data != `{"reason":"session_ended"}` || tail.closedAt().IsZero() || tail.closedAt().Sub(start) > limit {
						t.Fatalf("%+v, closed at %v", got, tail.closedAt())
					}
					if !other.closedAt().IsZero() {
						t.Fatal("the stream of another user was cut")
					}
				})
			})
		}
	}
}

func TestLiveStreamDoesNotRenewTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		start := time.Now()
		tail := w.watch("alice", myLiveRoute)
		got := tail.after(sessionTTL + liveHeartbeat)
		if last := got[len(got)-1]; last.event != "bye" || last.at.Sub(start) < sessionTTL {
			t.Fatalf("%+v after %v", last, last.at.Sub(start))
		}
	})
}

func TestLiveClientThatNeverReadsIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		route := w.route("laptop", "shared", "m", "std-1")
		gone := w.watchWithoutReading("admin", liveRoute)
		tail := w.watch("admin", liveRoute)
		synctest.Wait()
		start := time.Now()
		for i := range 30 {
			w.script.put(fmt.Sprint(i), route)
			wantNumbers(t, tail.frame(liveBeat), fmt.Sprintf("in_flight=%d", i+1))
		}
		if took := time.Since(start); took != 30*liveBeat {
			t.Fatalf("the sampling waited: 30 beats took %v", took)
		}
		select {
		case after := <-gone:
			if after < liveWriteWait || after > liveWriteWait+2*liveBeat {
				t.Fatalf("dropped after %v", after)
			}
		default:
			t.Fatal("a client that never reads is still connected")
		}
		w.h.live.mu.Lock()
		defer w.h.live.mu.Unlock()
		if n := len(w.h.live.watchers); n != 1 {
			t.Fatalf("%d watchers left", n)
		}
	})
}

func TestStoppingStreamsWaitsForNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		gone := w.watchWithoutReading("admin", liveRoute)
		tail := w.watch("alice", myLiveRoute)
		tail.after(3 * time.Second)
		late := w.watchWithoutReading("bob", myLiveRoute)
		synctest.Wait()
		start := time.Now()
		w.h.StopStreams()
		w.h.StopStreams()
		if got := tail.after(0); len(got) != 1 || got[0].data != `{"reason":"shutting_down"}` || !tail.closedAt().Equal(start) {
			t.Fatalf("%+v, closed at %v", got, tail.closedAt())
		}
		<-gone
		if <-late; time.Since(start) > 2*liveStopWait {
			t.Fatalf("a blocked write held the stop for %v", time.Since(start))
		}
		res := signedIn(t, w.h, "alice").send("GET", myLiveRoute, "")
		wantCode(t, res, http.StatusServiceUnavailable, "live_unavailable")
		if n := w.script.watches(); n != 0 || res.Header().Get("Retry-After") != "5" {
			t.Fatalf("%d samplings, headers %v", n, res.Header())
		}
	})
}

func TestBeatsFollowAClockThatJumps(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct{ now, last, want time.Duration }{
		{now: 130 * time.Millisecond, last: -time.Hour, want: 500 * time.Millisecond},
		{now: 500 * time.Millisecond, last: 500 * time.Millisecond, want: time.Second},
		{now: 499 * time.Millisecond, last: 500 * time.Millisecond, want: time.Second},
		{now: 2700 * time.Millisecond, last: 500 * time.Millisecond, want: 3 * time.Second},
	} {
		if got := nextBeat(base.Add(tc.now), base.Add(tc.last)); !got.Equal(base.Add(tc.want)) {
			t.Errorf("%v after a beat at %v: next %v, want %v", tc.now, tc.last, got.Sub(base), tc.want)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		w.h.now = func() time.Time { return stateFixtureNow }
		tail := w.watch("admin", liveRoute)
		if got := tail.after(10 * time.Second); len(got) < 2 || len(got) > 21 {
			t.Fatalf("a clock that stands still gave %d messages in 10 seconds", len(got))
		}
	})
}

type pausingTail struct {
	*liveTail
	once    sync.Once
	hold    <-chan struct{}
	blocked chan<- struct{}
}

func (p *pausingTail) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("event: frame")) {
		p.once.Do(func() {
			p.blocked <- struct{}{}
			<-p.hold
		})
	}
	return p.liveTail.Write(b)
}

func TestSlowWatcherReceivesLatestFrameAfterUnblocking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		route := w.route("laptop", "shared", "m", "std-1")
		r, token, hangUp := w.request("admin", liveRoute)
		defer hangUp()
		hold := make(chan struct{})
		blocked := make(chan struct{}, 1)
		base := &liveTail{ResponseRecorder: httptest.NewRecorder(), t: t, token: token, hangUp: hangUp}
		pausing := &pausingTail{liveTail: base, hold: hold, blocked: blocked}
		go w.h.ServeHTTP(pausing, r)
		synctest.Wait()
		time.Sleep(liveBeat)
		<-blocked
		for i := 1; i <= 3; i++ {
			w.script.put(fmt.Sprint(i), route)
			time.Sleep(liveBeat)
		}
		synctest.Wait()
		close(hold)
		got := base.after(0)
		if len(got) != 3 || got[1].event != "frame" || got[2].event != "frame" {
			t.Fatalf("got %+v", got)
		}
		wantNumbers(t, got[1].decode(t), "in_flight=0")
		wantNumbers(t, got[2].decode(t), "in_flight=3")
	})
}
