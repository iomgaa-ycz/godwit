package admin

import (
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

var snapshotPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{9}Z$`)

func viewJSON(t *testing.T, a engine.AdminAccount) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(accountView(a, nil, presets(), stateNow))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAccountViewAdmissionObjectReplacesFlatCounters(t *testing.T) {
	got := viewJSON(t, stateAccount(func(a *engine.AdminAccount) { a.Admission = admission.Status{InFlight: 3, Queued: 2} }))
	if string(got["admission"]) != `{"active":3,"queued":2}` {
		t.Fatalf("admission %s", got["admission"])
	}
	for _, old := range []string{"in_flight", "queued"} {
		if _, ok := got[old]; ok {
			t.Fatalf("%s is still a top-level field", old)
		}
	}
}

func TestAccountViewNormalizesTheBreakerAtTheReadTime(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     breaker.Status
		callable   bool
		state      string
		recovers   string
		storedOpen string
		storedKind string
	}{
		{"open not yet expired", breaker.Status{State: breaker.Open, Until: stateNow.Add(time.Minute)}, false, "breaker_open", `"2026-12-14T12:01:00Z"`, `"2026-12-14T12:01:00Z"`, "open"},
		{"open expired", breaker.Status{State: breaker.Open, Until: stateNow.Add(-time.Minute)}, true, "half_open", "null", `"2026-12-14T11:59:00Z"`, "open"},
		{"open expiring exactly now", breaker.Status{State: breaker.Open, Until: stateNow}, true, "half_open", "null", `"2026-12-14T12:00:00Z"`, "open"},
		{"half open", breaker.Status{State: breaker.HalfOpen}, false, "half_open", "null", "null", "half_open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.status
			got := viewJSON(t, stateAccount(func(a *engine.AdminAccount) { a.Breaker, a.Callable = &status, tc.callable }))
			if string(got["state"]) != `"`+tc.state+`"` || string(got["state_reason"]) != `"breaker"` || string(got["recovers_at"]) != tc.recovers {
				t.Fatalf("state %s reason %s recovers_at %s", got["state"], got["state_reason"], got["recovers_at"])
			}
			var stored struct {
				State     string          `json:"state"`
				OpenUntil json.RawMessage `json:"open_until"`
			}
			if err := json.Unmarshal(got["breaker"], &stored); err != nil {
				t.Fatal(err)
			}
			if stored.State != tc.storedKind || string(stored.OpenUntil) != tc.storedOpen {
				t.Fatalf("breaker object %s", got["breaker"])
			}
			if want := map[bool]string{true: "true", false: "false"}[tc.callable]; string(got["callable"]) != want {
				t.Fatalf("callable %s", got["callable"])
			}
		})
	}
}

type nowRecorder struct {
	*backend
	seen []time.Time
}

func (r *nowRecorder) AdminAccounts(now time.Time) []engine.AdminAccount {
	r.seen = append(r.seen, now)
	return r.backend.AdminAccounts(now)
}

func (r *nowRecorder) AdminAccount(id string, now time.Time) (engine.AdminAccount, error) {
	r.seen = append(r.seen, now)
	return r.backend.AdminAccount(id, now)
}

func TestSnapshotAtIsTheSingleReadTimeOfBothAccountRoutes(t *testing.T) {
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/accounts/a"} {
		h, key, _ := detailFixture(t, "detail_current")
		rec := &nowRecorder{backend: h.backend.(*backend)}
		h.backend = rec
		tick := time.Date(2026, 1, 2, 3, 4, 5, 120_000_000, time.FixedZone("x", 3600))
		h.now = func() time.Time {
			tick = tick.Add(time.Nanosecond)
			return tick
		}
		var answer struct {
			SnapshotAt string `json:"snapshot_at"`
		}
		if err := json.Unmarshal(request(t, h, key, "GET", path, "", nil).Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		if !snapshotPattern.MatchString(answer.SnapshotAt) {
			t.Fatalf("%s: snapshot_at %q", path, answer.SnapshotAt)
		}
		if len(rec.seen) != 1 || answer.SnapshotAt != snapshotTime(rec.seen[0]) {
			t.Fatalf("%s: snapshot_at %q, backend read at %v", path, answer.SnapshotAt, rec.seen)
		}
	}
}

func TestSnapshotTimeFormat(t *testing.T) {
	for in, want := range map[time.Time]string{
		time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC):                  "2026-01-02T00:00:00.000000000Z",
		time.Date(2026, 1, 2, 3, 4, 5, 120_000_000, time.UTC):        "2026-01-02T03:04:05.120000000Z",
		time.Date(2026, 1, 2, 4, 4, 5, 1, time.FixedZone("x", 3600)): "2026-01-02T03:04:05.000000001Z",
		time.Date(2026, 12, 31, 23, 59, 59, 999_999_999, time.UTC):   "2026-12-31T23:59:59.999999999Z",
	} {
		if got := snapshotTime(in); got != want {
			t.Fatalf("%v: %s, want %s", in, got, want)
		}
	}
}

func TestSharedAccountCasesCarrySnapshotAt(t *testing.T) {
	doc := contractDocument(t)
	seen := map[string]int{}
	for _, c := range sharedCases(t) {
		if c.Request.Method != "GET" || c.Expect.Status != 200 {
			continue
		}
		pattern := casePattern(t, doc, c.Request)
		if pattern != "/admin/v1/accounts" && pattern != "/admin/v1/accounts/{id}" {
			continue
		}
		seen[pattern]++
		var body struct {
			SnapshotAt string `json:"snapshot_at"`
		}
		if err := json.Unmarshal(c.Expect.Body, &body); err != nil {
			t.Fatal(err)
		}
		if !snapshotPattern.MatchString(body.SnapshotAt) {
			t.Fatalf("%s: snapshot_at %q", c.ID, body.SnapshotAt)
		}
	}
	if seen["/admin/v1/accounts"] == 0 || seen["/admin/v1/accounts/{id}"] == 0 {
		t.Fatalf("snapshot_at is not covered on both routes: %v", seen)
	}
}
