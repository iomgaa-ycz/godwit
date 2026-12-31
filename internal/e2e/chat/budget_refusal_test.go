package chat_test

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/anthropicmessages"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openairesponses"
	"github.com/iomgaa-ycz/godwit/plugins/policy/experiment"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
)

type surface struct {
	name, path   string
	ask          func(stream bool) string
	types        map[int]string
	whole, frame string
}

var openAITypes = map[int]string{400: "invalid_request_error", 403: "permission_error", 404: "invalid_request_error", 429: "rate_limit_error", 503: "server_error"}

var surfaces = []surface{
	{
		"chat", openaichat.Path, func(stream bool) string { return request(stream, "") }, openAITypes,
		`{"error":{"code":"%[2]s","message":%[3]q,"type":"%[1]s"}}`,
		"data: " + `{"error":{"code":"%[2]s","message":%[3]q,"type":"%[1]s"}}` + "\n\n",
	},
	{
		"responses", openairesponses.Path, func(stream bool) string { return responsesBody(stream, "") }, openAITypes,
		`{"error":{"code":"%[2]s","message":%[3]q,"type":"%[1]s"}}`,
		"event: response.failed\ndata: " + `{"response":{"error":{"code":"%[2]s","message":%[3]q},"status":"failed"},"sequence_number":0,"type":"response.failed"}` + "\n\n%.0[1]s",
	},
	{
		"messages", anthropicmessages.Path, messagesBody,
		map[int]string{400: "invalid_request_error", 403: "permission_error", 404: "not_found_error", 429: "rate_limit_error", 503: "api_error"},
		`{"error":{"details":{"error_code":"%[2]s"},"message":%[3]q,"type":"%[1]s"},"type":"error"}`,
		"event: error\ndata: " + `{"error":{"details":{"error_code":"%[2]s"},"message":%[3]q,"type":"%[1]s"},"type":"error"}` + "\n\n",
	},
}

type spent struct {
	status     int
	code       string
	wait       time.Duration
	retryAfter string
	advice     string
}

var spents = []spent{
	{429, budgetsapi.ReasonBudgetExceeded, 90*time.Second + time.Millisecond, "91", "false"},
	{429, budgetsapi.ReasonBudgetExceeded, 0, "", "false"},
	{403, budgetsapi.ReasonModelUnpriced, 0, "", ""},
	{503, budgetsapi.ReasonBudgetLogUnwritable, 0, "", ""},
}

const spentMessage = `budget "rule-e2e" refused the call`

func (s spent) reject() *contract.Reject {
	return &contract.Reject{
		Status: s.status, Message: spentMessage, Code: s.code,
		Err: fmt.Errorf("reserve: %w", &budgetsapi.Refusal{RuleID: "rule-e2e", Reason: s.code, Wait: s.wait}),
	}
}

func (s surface) answer(layout string, status int, code, message string) string {
	return fmt.Sprintf(layout, s.types[status], code, message)
}

func (s surface) wants(t *testing.T, r reply, status int, code, message, retryAfter, advice string) {
	t.Helper()
	if want := s.answer(s.whole, status, code, message); r.status != status || string(r.body) != want {
		t.Fatalf("status %d body %s\nwant %d %s", r.status, r.body, status, want)
	}
	if h := r.header; h.Get("Retry-After") != retryAfter || h.Get("X-Should-Retry") != advice || h.Get("X-Godwit-Outcome") != "refused" || h.Get("X-Godwit-Account") != "" {
		t.Fatalf("headers %v, want Retry-After %q and X-Should-Retry %q", h, retryAfter, advice)
	}
}

func refusalWorld(t *testing.T, o options) *world {
	t.Helper()
	return refusalWorldIn(t, t.TempDir(), o)
}

func refusalWorldIn(t *testing.T, dir string, o options) *world {
	t.Helper()
	never := neverCalled(t, "a refused call")
	o.accounts = []account.Account{account1("c1", never.base(), upKey), messagesAccount("m1", never.srv.URL)}
	o.enabled = []string{anthropicmessages.ID, anthropic.ID, online.ID, experiment.ID}
	return responsesWorldIn(t, dir, o, responsesUp(t, func(http.ResponseWriter, *http.Request) {
		t.Error("the Responses upstream got a refused call")
	}))
}

func (w *world) refusedCalls(codes ...string) {
	w.t.Helper()
	var ended []string
	for _, r := range w.records() {
		if r.Kind != contract.RecordCallEnd {
			continue
		}
		if ended = append(ended, r.Call.Code); r.Outcome != contract.OutcomeRefused || len(r.Call.Attempts) != 0 {
			w.t.Errorf("call ended %s with %d attempts", r.Outcome, len(r.Call.Attempts))
		}
	}
	if got, want := strings.Join(ended, " "), strings.Join(codes, " "); got != want {
		w.t.Errorf("ledger codes %s\nwant %s", got, want)
	}
	if got, want := strings.Join(w.m.snapshot().journal, " "), strings.TrimSpace(strings.Repeat("Reserve ", len(codes))); got != want {
		w.t.Errorf("meter journal %s\nwant %s", got, want)
	}
}

func TestBudgetRefusalAnswers(t *testing.T) {
	for _, mode := range []string{"", online.ID, experiment.ID} {
		t.Run(cmp.Or(mode, contract.StandardPolicy), func(t *testing.T) {
			var now atomic.Pointer[contract.Reject]
			w := refusalWorld(t, options{refuse: func(context.Context) error { return now.Load() }})
			hdr := map[string]string{"Authorization": "Bearer " + callerKey}
			if mode != "" {
				hdr[contract.HeaderPolicy] = mode
			}
			var codes []string
			for _, s := range surfaces {
				for _, refusal := range spents {
					for _, stream := range []bool{false, true} {
						now.Store(refusal.reject())
						s.wants(t, w.send(s.path, s.ask(stream), hdr), refusal.status, refusal.code, spentMessage, refusal.retryAfter, refusal.advice)
						codes = append(codes, refusal.code)
					}
				}
			}
			w.refusedCalls(codes...)
		})
	}
}

func TestBudgetRefusalAfterKeepalive(t *testing.T) {
	root := t.TempDir()
	subDir := func(t *testing.T) string {
		t.Helper()
		dir := filepath.Join(root, strings.ReplaceAll(t.Name(), "/", "_"))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, s := range surfaces {
		for _, refusal := range []spent{spents[0], spents[2], spents[3]} {
			t.Run(s.name+"/"+refusal.code, func(t *testing.T) {
				t.Parallel()
				release := make(chan struct{})
				let := sync.OnceFunc(func() { close(release) })
				w := refusalWorldIn(t, subDir(t), options{refuse: func(ctx context.Context) error {
					select {
					case <-release:
					case <-ctx.Done():
					}
					return refusal.reject()
				}})
				defer let()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.srv.URL+s.path, strings.NewReader(s.ask(true)))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+callerKey)
				res, err := w.srv.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := res.Body.Close(); err != nil {
						t.Error(err)
					}
				}()
				body := bufio.NewReader(res.Body)
				readUntil(t, body, ": keepalive")
				let()
				rest, err := io.ReadAll(body)
				if err != nil {
					t.Fatal(err)
				}
				if want := s.answer(s.frame, refusal.status, refusal.code, spentMessage); res.StatusCode != http.StatusOK || string(rest) != want {
					t.Fatalf("status %d, after the keepalive %q\nwant %q", res.StatusCode, rest, want)
				}
				if res.Header.Values("X-Should-Retry") != nil || res.Header.Values("Retry-After") != nil {
					t.Fatalf("headers %v", res.Header)
				}
				w.refusedCalls(refusal.code)
			})
		}
		t.Run(s.name+"/whole", func(t *testing.T) {
			t.Parallel()
			w := refusalWorldIn(t, subDir(t), options{refuse: func(context.Context) error {
				time.Sleep(16 * time.Second)
				return spents[0].reject()
			}})
			s.wants(t, w.send(s.path, s.ask(false), codexHeaders), 429, spents[0].code, spentMessage, "91", "false")
			w.refusedCalls(spents[0].code)
		})
	}
}

type panickingHint struct{}

func (panickingHint) Error() string { return "hint" }

func (panickingHint) RetryAfter() time.Duration { panic("no hint") }

func TestRefusalWithAPanickingHintIsAnInternalError(t *testing.T) {
	w := refusalWorld(t, options{refuse: func(context.Context) error {
		return &contract.Reject{Status: http.StatusTooManyRequests, Code: budgetsapi.ReasonBudgetExceeded, Err: panickingHint{}}
	}})
	for range 2 {
		r := w.call(request(false, ""))
		if r.status != 500 || string(r.body) != `{"error":{"code":"internal_error","message":"internal error","type":"server_error"}}` || r.header.Values("X-Should-Retry") != nil {
			t.Fatalf("status %d headers %v body %s", r.status, r.header, r.body)
		}
	}
	w.wantFailures(contract.OutcomeInternal, contract.OutcomeInternal)
}

func TestOtherRefusalsKeepTheirAnswers(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	w := refusalWorld(t, options{
		authCfg: `{"no_project":"reject","keys":[{"id":"lab-a","key":"` + callerKey + `","projects":["full","lab"]}]}`,
		eng: engine.Options{Projects: map[string]engine.Project{
			"full": {Limits: admission.Limits{MaxConcurrency: 1, QueueWait: time.Millisecond}, Written: engine.LimitFields{MaxConcurrency: true, QueueWait: true}},
			"lab":  {Models: []string{"else"}},
		}},
		refuse: func(context.Context) error {
			entered <- struct{}{}
			<-release
			return spents[2].reject()
		},
	})
	in := func(project string) map[string]string {
		h := map[string]string{"Authorization": "Bearer " + callerKey}
		if project != "" {
			h[contract.HeaderProject] = project
		}
		return h
	}
	held := make(chan reply, 1)
	go callInto(t.Context(), w, in("full"), held)
	within(t, entered, "the held call reaching the meter")
	for _, s := range surfaces {
		for _, stream := range []bool{false, true} {
			ask := s.ask(stream)
			s.wants(t, w.send(s.path, ask, in("")), 400, "project_required", "this key must name a project in X-Godwit-Project", "", "")
			s.wants(t, w.send(s.path, ask, in("lab")), 403, "model_not_allowed", `model "`+model+`" is not allowed`, "", "")
			s.wants(t, w.send(s.path, strings.Replace(ask, model, "ghost", 1), in("full")), 404, "model_not_found", `model "ghost" is not served by this gateway`, "", "")
			s.wants(t, w.send(s.path, ask, in("full")), 429, "project_full", `project "full" is at its concurrency limit and the call waited past queue_wait`, "1", "")
		}
	}
	let()
	if r := within(t, held, "the held call"); r.status != http.StatusForbidden {
		t.Fatalf("the held call got %d %s", r.status, r.body)
	}
}
