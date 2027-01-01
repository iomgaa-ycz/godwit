package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

type capturedLogs struct{ bytes.Buffer }

func gatewayHandler(t *testing.T, name string) (*Handler, string, *bytes.Buffer) {
	t.Helper()
	h, key := gatewayFixture(t, name)
	logs := &capturedLogs{}
	h.log = slog.New(slog.NewTextHandler(logs, nil))
	return h, key, &logs.Buffer
}

func getJSON(t *testing.T, h *Handler, key, path string, out any) *httptest.ResponseRecorder {
	t.Helper()
	w := request(t, h, key, "GET", path, "", nil)
	if out != nil && w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func TestStatusStageCountsAndProjects(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_status")
	var got statusAnswer
	getJSON(t, h, key, "/admin/v1/status", &got)
	if got.InFlight != 3 || got.Queued != 1 {
		t.Fatalf("in_flight %d queued %d", got.InFlight, got.Queued)
	}
	if !slices.Equal(got.RunningProjects, []string{"alpha", "beta"}) {
		t.Fatalf("projects %v", got.RunningProjects)
	}
	if got.SnapshotAt != "2026-01-02T00:00:00.000000000Z" || got.ProcessStart != "2026-01-01T00:00:00.123456789Z" {
		t.Fatalf("times %s %s", got.SnapshotAt, got.ProcessStart)
	}
}

func TestStatusAndLiveFrameCountTheSameCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		listed := w.h.reads.Calls.(*fakeCalls)
		for i, stage := range []contract.WaitStage{contract.WaitQuotaRestore, contract.WaitProject, contract.WaitRPM, "unheard of"} {
			listed.calls = append(listed.calls, fixtureCall(strconv.Itoa(i), "shared", stage))
		}
		for _, call := range listed.calls {
			w.script.put(call.ID, engine.LiveRoute{Project: call.Project}, inPhase(call.Phase))
		}
		status, frame := signedIn(t, w.h, "admin").read("status"), w.watch("admin", liveRoute).frame(600*time.Millisecond)
		if status["in_flight"] != frame["in_flight"] || status["queued"] != frame["queued"] || frame["queued"] == 0.0 || frame["waiting"] == 0.0 {
			t.Fatalf("status %v and %v, frame %v", status["in_flight"], status["queued"], frame)
		}
	})
}

func TestStatusTakesOneInstantForEverySource(t *testing.T) {
	w := standardGateway()
	h, key, _ := adminFixture(t, false)
	step := 0
	h.now = func() time.Time { step++; return stateFixtureNow.Add(time.Duration(step) * time.Hour) }
	var seen []time.Time
	h.backend = &recordingBackend{backend: h.backend.(*backend), seen: &seen}
	w.config().apply(h)
	var got statusAnswer
	getJSON(t, h, key, "/admin/v1/status", &got)
	if len(w.calls.nows) != 1 || len(w.view.nowSeen) != 1 || len(seen) != 1 {
		t.Fatalf("reads: calls %v, view %v, accounts %v", w.calls.nows, w.view.nowSeen, seen)
	}
	if !w.calls.nows[0].Equal(w.view.nowSeen[0]) || !seen[0].Equal(w.view.nowSeen[0]) || got.SnapshotAt != snapshotTime(seen[0]) {
		t.Fatal("sources did not share the snapshot instant")
	}
}

type recordingBackend struct {
	*backend
	seen *[]time.Time
}

func (r *recordingBackend) AdminAccounts(now time.Time) []engine.AdminAccount {
	*r.seen = append(*r.seen, now)
	return r.backend.AdminAccounts(now)
}

func TestStatusAccountsEqualTheListProjection(t *testing.T) {
	names := []string{"", "balance_exhausted", "quota_window", "quota_cooling", "breaker_open", "breaker_expired", "half_open", "cooling_rate_limit", "cooling_source_dead", "low_balance", "quota_tight"}
	h, key, _ := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	list := &stateListBackend{backend: h.backend.(*backend)}
	for i, name := range names {
		a := list.account("acct-" + string(rune('a'+i)))
		if name != "" {
			applyState(&a, name)
		}
		if i%3 == 0 {
			a.CredentialLocked, a.Callable = true, false
		}
		list.accounts = append(list.accounts, a)
	}
	h.backend = list
	w := standardGateway()
	w.config().apply(h)
	var accounts struct {
		Accounts []accountStatus `json:"accounts"`
	}
	getJSON(t, h, key, "/admin/v1/accounts", &accounts)
	var got statusAnswer
	getJSON(t, h, key, "/admin/v1/status", &got)
	want := statusAccounts{Total: len(accounts.Accounts), NeedsPerson: []string{}}
	for _, a := range accounts.Accounts {
		if a.Callable {
			want.Callable++
		}
		if a.NeedsPerson {
			want.NeedsPerson = append(want.NeedsPerson, a.ID)
		}
	}
	slices.Sort(want.NeedsPerson)
	if got.Accounts.Total != want.Total || got.Accounts.Callable != want.Callable || !slices.Equal(got.Accounts.NeedsPerson, want.NeedsPerson) {
		t.Fatalf("status %+v list %+v", got.Accounts, want)
	}
	if want.Callable == 0 || want.Callable == want.Total || len(want.NeedsPerson) < 3 {
		t.Fatalf("the table does not separate callable and needs_person: %+v", want)
	}
}

type stateListBackend struct {
	*backend
	accounts []engine.AdminAccount
}

func (s *stateListBackend) AdminAccounts(time.Time) []engine.AdminAccount { return s.accounts }

func TestStatusReadFailureAndCancellation(t *testing.T) {
	boom := errors.New("test-only-read-marker")
	t.Run("error drops the whole read", func(t *testing.T) {
		h, key, logs := gatewayHandler(t, "gateway_status")
		w := standardGateway()
		w.calls.hook = func(context.Context, time.Time) ([]ledgerapi.AdminCall, error) {
			return []ledgerapi.AdminCall{fixtureCall("x", "p", "")}, boom
		}
		w.config().apply(h)
		rec := request(t, h, key, "GET", "/admin/v1/status", "", nil)
		wantCode(t, rec, 500, "internal_error")
		if strings.Contains(rec.Body.String()+logs.String(), "test-only-read-marker") || strings.Contains(rec.Body.String(), `"p"`) {
			t.Fatal("error text or a partial read reached the answer")
		}
		if w.views != 0 {
			t.Fatal("the gateway view was taken after a failed read")
		}
	})
	t.Run("cancelled while reading", func(t *testing.T) {
		h, key, _ := gatewayHandler(t, "gateway_status")
		w := standardGateway()
		ctx, cancel := context.WithCancel(t.Context())
		w.calls.hook = func(context.Context, time.Time) ([]ledgerapi.AdminCall, error) {
			cancel()
			return nil, context.Canceled
		}
		w.config().apply(h)
		r := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/status", nil)
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
		r.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Body.Len() != 0 {
			t.Fatalf("an answer was written after cancellation: %s", rec.Body.String())
		}
	})
	t.Run("cancelled before the success is written", func(t *testing.T) {
		h, key, _ := gatewayHandler(t, "gateway_status")
		w := standardGateway()
		ctx, cancel := context.WithCancel(t.Context())
		w.view.service = fakeKeys{}
		w.calls.hook = func(context.Context, time.Time) ([]ledgerapi.AdminCall, error) {
			return w.calls.calls, nil
		}
		w.config().apply(h)
		wrapped := h.reads.Gateway
		h.reads.Gateway = func() GatewayView { cancel(); return wrapped() }
		r := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/status", nil)
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
		r.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Body.Len() != 0 {
			t.Fatalf("a success was written after cancellation: %s", rec.Body.String())
		}
		if w.view.released != 1 {
			t.Fatal("the gateway view was not released")
		}
	})
}

func TestStatusLastReloadTimeIsTruncatedToMilliseconds(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_status_reloaded")
	var got statusAnswer
	getJSON(t, h, key, "/admin/v1/status", &got)
	if got.LastReload == nil || got.LastReload.At != "2026-01-01T23:59:58.987Z" {
		t.Fatalf("%+v", got.LastReload)
	}
	h, key, _ = gatewayHandler(t, "gateway_status")
	var raw map[string]json.RawMessage
	getJSON(t, h, key, "/admin/v1/status", &raw)
	if string(raw["last_reload"]) != "null" {
		t.Fatal("a reload that never happened is not null")
	}
}

func TestGatewayReadsReleaseTheViewAndTakeItOnce(t *testing.T) {
	for _, path := range []string{"/admin/v1/status", "/admin/v1/config", "/admin/v1/plugins", "/admin/v1/capabilities"} {
		h, key, _ := gatewayHandler(t, "gateway_plugins")
		w := standardGateway()
		w.config().apply(h)
		if rec := getJSON(t, h, key, path, nil); rec.Code != 200 {
			t.Fatal(path, rec.Code)
		}
		if w.views != 1 || w.view.released != 1 {
			t.Fatalf("%s: views %d released %d", path, w.views, w.view.released)
		}
	}
}

func TestGatewayReadsAreNotWriteOperations(t *testing.T) {
	h, key, logs := gatewayHandler(t, "gateway_status")
	for _, path := range []string{"/admin/v1/status", "/admin/v1/config", "/admin/v1/plugins", "/admin/v1/capabilities"} {
		rec := getJSON(t, h, key, path, nil)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, rec.Code, rec.Header())
		}
	}
	if strings.Contains(logs.String(), "management operation") {
		t.Fatal("a read was logged as an operation")
	}
	for k := range h.guard.Counts() {
		if strings.HasPrefix(k.Event, "write_") {
			t.Fatal("a read was counted as a write", k)
		}
	}
}

func TestGatewayReadsWithoutConfiguredDependenciesAreInternalErrors(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	for _, path := range []string{"/admin/v1/status", "/admin/v1/config", "/admin/v1/plugins", "/admin/v1/capabilities"} {
		wantCode(t, request(t, h, key, "GET", path, "", nil), 500, "internal_error")
	}
}

func TestGatewayReadsPanicBecomesInternalError(t *testing.T) {
	for _, path := range []string{"/admin/v1/status", "/admin/v1/config", "/admin/v1/plugins", "/admin/v1/capabilities"} {
		h, key, _ := gatewayHandler(t, "gateway_failure")
		wantCode(t, request(t, h, key, "GET", path, "", nil), 500, "internal_error")
	}
}

func TestConfigKeysOrderingAndCompleteness(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_config")
	w := standardGateway()
	w.view.service = fakeKeys{infos: []authapi.KeyInfo{
		{ID: "b", Projects: []string{"z", "a"}, DirectKey: true}, {ID: "a", Projects: []string{"x"}}, {ID: "b", Projects: []string{"first-listed"}},
	}}
	w.view.auth = []string{"static-keys", "token-auth"}
	w.config().apply(h)
	var got configAnswer
	getJSON(t, h, key, "/admin/v1/config", &got)
	var ids, projects []string
	for _, k := range got.Keys {
		ids = append(ids, k.ID)
		projects = append(projects, strings.Join(k.Projects, ","))
	}
	if !slices.Equal(ids, []string{"a", "b", "b"}) || !slices.Equal(projects, []string{"x", "a,z", "first-listed"}) {
		t.Fatalf("keys %v %v", ids, projects)
	}
	if !got.KeysListed || got.KeysComplete || got.KeysError != nil {
		t.Fatalf("two auth plugins, one list: %+v", got)
	}
	h, key, _ = gatewayHandler(t, "gateway_config")
	w = standardGateway()
	w.view.service = fakeKeys{}
	w.config().apply(h)
	var raw map[string]json.RawMessage
	getJSON(t, h, key, "/admin/v1/config", &raw)
	if string(raw["keys"]) != "[]" || string(raw["keys_listed"]) != "true" || string(raw["keys_error"]) != "null" {
		t.Fatalf("an empty successful list is mistaken for a failure: %s", raw["keys"])
	}
}

func TestConfigKeysOfTheStoreAreListedBesideTheStaticOnes(t *testing.T) {
	read := func(change func(*fakeView)) configAnswer {
		t.Helper()
		h, key, _ := gatewayHandler(t, "gateway_config")
		w := standardGateway()
		w.view.service = fakeKeys{infos: []authapi.KeyInfo{{ID: "lab", Projects: []string{"eval"}}}}
		w.view.stored = fakeKeys{infos: []authapi.KeyInfo{{ID: "key_1", Projects: []string{"~alice"}, NoProject: "personal"}}}
		w.view.auth = []string{"static-keys", "store-keys"}
		change(w.view)
		w.config().apply(h)
		var got configAnswer
		getJSON(t, h, key, "/admin/v1/config", &got)
		return got
	}
	got := read(func(v *fakeView) {
		v.projects = append(slices.Clone(v.projects), engine.AdminProject{Name: "shared", Policy: "standard", Stored: true}, engine.AdminProject{Name: "attic", Stored: true})
	})
	if len(got.Keys) != 2 || got.Keys[0].ID != "key_1" || got.Keys[0].Source != "store-keys" || got.Keys[1].Source != "static-keys" || !got.KeysListed || !got.KeysComplete {
		t.Fatalf("both lists: %+v", got.Keys)
	}
	if got.Keys[0].Origin != "store" || got.Keys[1].Origin != "config" || got.Keys[0].NoProject == nil || *got.Keys[0].NoProject != "personal" {
		t.Fatalf("key origins: %+v", got.Keys)
	}
	origins := map[string]string{}
	for _, p := range got.Projects {
		origins[p.Name] = p.Origin
	}
	if want := map[string]string{"attic": "store", "eval": "config", "night": "config", "ops": "config", "shared": "store"}; !maps.Equal(origins, want) {
		t.Fatalf("project origins %v, want %v", origins, want)
	}
	if !slices.IsSortedFunc(got.Projects, func(a, b configProject) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatalf("projects are not sorted: %+v", got.Projects)
	}
	got = read(func(v *fakeView) { v.absent, v.auth = true, []string{"store-keys"} })
	if len(got.Keys) != 1 || !got.KeysListed || !got.KeysComplete || got.KeysError != nil {
		t.Fatalf("only stored keys: %+v", got)
	}
	got = read(func(v *fakeView) { v.stored = partialLister{} })
	if len(got.Keys) != 0 || got.KeysListed || got.KeysComplete || got.KeysError == nil || *got.KeysError != "failed" {
		t.Fatalf("one of two lists failed: %+v", got)
	}
}

func TestConfigKeyFailuresDropEverythingAndStaySilent(t *testing.T) {
	for _, tc := range []struct{ name, fixture, want string }{
		{"no service", "gateway_config_no_service", "no_service"},
		{"interface", "gateway_config_mismatch", "interface_mismatch"},
		{"panic", "gateway_config_failed", "failed"},
		{"error", "gateway_config_error", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, key, logs := gatewayHandler(t, tc.fixture)
			rec := request(t, h, key, "GET", "/admin/v1/config", "", nil)
			if rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body.String())
			}
			var got configAnswer
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.KeysError == nil || *got.KeysError != tc.want || got.KeysListed || got.KeysComplete || len(got.Keys) != 0 {
				t.Fatalf("%+v", got)
			}
			for _, marker := range []string{"test-only-panic-marker", "test-only-error-marker"} {
				if strings.Contains(rec.Body.String()+logs.String(), marker) {
					t.Fatal("a failure value reached the answer or the log")
				}
			}
		})
	}
}

func TestConfigKeyListerDropsAPartialListOnPanic(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_config")
	w := standardGateway()
	w.view.service = partialLister{}
	w.config().apply(h)
	var got configAnswer
	getJSON(t, h, key, "/admin/v1/config", &got)
	if len(got.Keys) != 0 || got.KeysListed || got.KeysError == nil || *got.KeysError != "failed" {
		t.Fatalf("%+v", got)
	}
}

type partialLister struct{}

func (partialLister) ListKeys(context.Context) ([]authapi.KeyInfo, error) {
	return []authapi.KeyInfo{{ID: "kept"}}, errors.New("half a list")
}

func TestConfigReadsTheEventSourceOnEveryRequest(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_config")
	w := standardGateway()
	current := ledgerapi.DefaultEventConfig()
	w.events = current
	cfg := w.config()
	cfg.Events = func() ledgerapi.EventConfig { return current }
	cfg.apply(h)
	var first, second configAnswer
	getJSON(t, h, key, "/admin/v1/config", &first)
	current.MergeGap, current.Budget.Hits = 7*time.Second, 99
	getJSON(t, h, key, "/admin/v1/config", &second)
	if first.Events.MergeGap != "5m0s" || second.Events.MergeGap != "7s" || second.Events.Budget.Hits != 99 {
		t.Fatalf("%+v %+v", first.Events, second.Events)
	}
}

func TestPluginsEnabledFollowsTheSameViewAndKeepsSlotOrder(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_plugins")
	var got struct {
		Slots []slotView `json:"slots"`
	}
	getJSON(t, h, key, "/admin/v1/plugins", &got)
	var names []string
	onPath := 0
	for _, s := range got.Slots {
		names = append(names, s.Slot)
		if s.OnPath {
			onPath++
		}
	}
	want := []string{"ingress", "kind", "auth", "transform", "cache", "meter", "strategy", "upstream", "translator", "policy", "observer", "sink", "store", "api"}
	if !slices.Equal(names, want) || onPath != 9 {
		t.Fatalf("slots %v", names)
	}
	for _, s := range got.Slots {
		if s.Slot == "sink" && (len(s.Plugins) != 1 || s.Plugins[0].Enabled || s.Plugins[0].Builtin) {
			t.Fatalf("a plugin that is not in the set: %+v", s)
		}
		if s.Slot == "store" && (s.Plugins == nil || len(s.Plugins) != 0) {
			t.Fatalf("an empty slot is not an empty array: %+v", s)
		}
	}
	w := standardGateway()
	w.manifests = append(w.manifests, pluginrt.ManifestInfo{ID: "both", Slots: []string{"observer", "api"}, Builtin: true}, pluginrt.ManifestInfo{ID: "a-both", Slots: []string{"api"}})
	w.view.members = append(w.view.members, "both")
	w.config().apply(h)
	getJSON(t, h, key, "/admin/v1/plugins", &got)
	for _, s := range got.Slots {
		switch s.Slot {
		case "observer":
			if len(s.Plugins) != 1 || s.Plugins[0].ID != "both" || !s.Plugins[0].Enabled {
				t.Fatalf("%+v", s)
			}
		case "api":
			if len(s.Plugins) != 2 || s.Plugins[1].ID != "both" || s.Plugins[0].ID != "a-both" || s.Plugins[0].Enabled {
				t.Fatalf("%+v", s)
			}
		}
	}
}

func TestCounterSlotsUseTheSingleVocabulary(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	h.backend = &countsBackend{backend: h.backend.(*backend), counts: map[hook.Key]uint64{
		{Slot: hook.SlotTranslate, PluginID: "p", Event: "e"}: 1, {Slot: hook.SlotRuntime, PluginID: "p", Event: "e"}: 2,
		{Slot: hook.SlotIngress, PluginID: "p", Event: "e"}: 3, {Slot: "engine", PluginID: "", Event: "e"}: 4,
	}}
	var got struct {
		Counters []counter `json:"counters"`
	}
	getJSON(t, h, key, "/admin/v1/counters", &got)
	slots := map[string]uint64{}
	for _, c := range got.Counters {
		slots[c.Slot] = c.Count
	}
	if slots["translator"] != 1 || slots["translate"] != 0 || slots["runtime"] != 2 || slots["ingress"] != 3 || slots["engine"] != 4 {
		t.Fatalf("%v", slots)
	}
	if !slices.IsSortedFunc(got.Counters, func(a, b counter) int { return strings.Compare(a.Slot, b.Slot) }) {
		t.Fatalf("not sorted by the written slot: %v", got.Counters)
	}
	known := map[string]bool{"runtime": true, "engine": true, "watcher": true}
	for _, s := range pluginrt.SlotTable() {
		known[s.Name] = true
	}
	for _, slot := range []string{hook.SlotIngress, hook.SlotKind, hook.SlotUpstream, hook.SlotTranslate, hook.SlotAuth, hook.SlotCache, hook.SlotMeter, hook.SlotStrategy, hook.SlotPolicy, hook.SlotTransform, hook.SlotSink, hook.SlotStore, hook.SlotAPI, hook.SlotObserver, hook.SlotRuntime} {
		if !known[counterSlot(slot)] {
			t.Fatalf("%s is written as %s, which is not in the vocabulary", slot, counterSlot(slot))
		}
	}
}

type countsBackend struct {
	*backend
	counts map[hook.Key]uint64
}

func (c *countsBackend) AdminCounters() map[hook.Key]uint64 { return c.counts }

func TestRestoreQuotaIsNormalizedAtTheAnswerInstant(t *testing.T) {
	past, future := stateFixtureNow.Add(-time.Minute), stateFixtureNow.Add(time.Hour)
	for _, tc := range []struct {
		name   string
		quota  *contract.QuotaRecord
		result string
		used   float64
		resets *string
	}{
		{"expired window", &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 80, Resets: past}}}, "restored", 0, nil},
		{"open window", &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 80, Resets: future}}}, "restored", 80, timestamp(future)},
		{"no reset time", &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 80}}}, "restored", 80, nil},
		{"balance window", &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "balance", Used: 100, Resets: past}}}, "restored", 0, nil},
		{"not restored", &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 80, Resets: past}}}, "not_restored", -1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, key, b := adminFixture(t, false)
			h.now = func() time.Time { return stateFixtureNow }
			b.quota = tc.quota
			h.manual = resultBackend{backend: b, result: tc.result}
			rec := request(t, h, key, "POST", "/admin/v1/accounts/restore", `{"account":"a"}`, nil)
			var got struct {
				Quota *quota `json:"quota"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body.String(), err)
			}
			if tc.used < 0 {
				if got.Quota == nil {
					return
				}
				t.Fatal("a reading is given although nothing was restored")
			}
			w := got.Quota.Windows[0]
			if w.Used != tc.used || (w.Resets == nil) != (tc.resets == nil) || w.Resets != nil && *w.Resets != *tc.resets {
				t.Fatalf("%+v", w)
			}
		})
	}
}

type resultBackend struct {
	*backend
	result string
}

func (r resultBackend) Restore(string) (engine.ManualResult, error) {
	if r.result != "restored" {
		return engine.ManualResult{Result: r.result}, nil
	}
	return engine.ManualResult{Result: r.result, Quota: r.quota}, nil
}

func TestRestoreQuotaEqualsTheAccountListQuotaAtTheSameInstant(t *testing.T) {
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	b.quota = &contract.QuotaRecord{ObservedAt: stateFixtureNow, Windows: []contract.QuotaWindow{
		{Name: "5h", Used: 40, Resets: stateFixtureNow.Add(-time.Hour), Span: 5 * time.Hour}, {Name: "week", Used: 70, Resets: stateFixtureNow.Add(time.Hour)},
	}, Balances: []contract.QuotaBalance{{Currency: "CNY", Total: "1.00"}}}
	var list struct {
		Accounts []struct {
			Quota json.RawMessage `json:"quota"`
		} `json:"accounts"`
	}
	getJSON(t, h, key, "/admin/v1/accounts", &list)
	rec := request(t, h, key, "POST", "/admin/v1/accounts/restore", `{"account":"a"}`, nil)
	var restored struct {
		Quota json.RawMessage `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if !jsonEqual(t, list.Accounts[0].Quota, restored.Quota) {
		t.Fatalf("list %s restore %s", list.Accounts[0].Quota, restored.Quota)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	ab, _ := json.Marshal(x)
	bb, _ := json.Marshal(y)
	return bytes.Equal(ab, bb)
}

func TestRequestedReloadUsesTheTrackedEntryOnlyForTheReloadRoute(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	w := &trackingReloader{}
	h.watcher = w
	h.writes = WriteConfig{}
	if rec := request(t, h, key, "POST", "/admin/v1/reload", "", nil); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if w.plain != 0 || w.tracked != 1 {
		t.Fatalf("plain %d tracked %d", w.plain, w.tracked)
	}
	if _, err := h.accountReload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.plain != 1 || w.tracked != 1 {
		t.Fatalf("account writes must not use the tracked entry: plain %d tracked %d", w.plain, w.tracked)
	}
}

type trackingReloader struct{ plain, tracked int }

func (r *trackingReloader) Reload(context.Context) (watcher.ReloadResult, error) {
	r.plain++
	return watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}, nil
}

func (r *trackingReloader) ReloadRequested(context.Context) (watcher.ReloadResult, error) {
	r.tracked++
	return watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}, nil
}

func TestConfigWithABlockedKeyListEndsWithTheRequest(t *testing.T) {
	h, key, _ := gatewayHandler(t, "gateway_config")
	w := standardGateway()
	w.view.service = fakeKeys{wait: make(chan struct{})}
	w.config().apply(h)
	ctx, cancel := context.WithCancel(t.Context())
	r := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/config", nil)
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
	r.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, r)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("the read ended before the key list returned")
	case <-time.After(50 * time.Millisecond):
	}
	w.view.mu.Lock()
	held := w.view.released
	w.view.mu.Unlock()
	if held != 0 {
		t.Fatal("the view was released while the key list was still being read")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a cancelled request stayed blocked in the key list")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("an answer was written after cancellation: %s", rec.Body.String())
	}
	if w.view.released != 1 {
		t.Fatalf("the view was released %d times", w.view.released)
	}
}

var _ RequestedReloader = (*watcher.Watcher)(nil)
