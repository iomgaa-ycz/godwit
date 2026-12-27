package admin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func statsAfterOneCall(t *testing.T) *callsWorld {
	t.Helper()
	w := newCallsWorld(t, true)
	w.finish(t, w.startCall(t))
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, body := w.get(t, "/admin/v1/calls?period=all")
		if status == 200 && body["total"] == float64(1) {
			return w
		}
		if time.Now().After(deadline) {
			t.Fatalf("the ended call never reached the ledger: %d %v", status, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func groupKey(t *testing.T, body map[string]any, index int) any {
	t.Helper()
	groups := listAt(t, body["groups"])
	if len(groups) <= index {
		t.Fatalf("groups %v", groups)
	}
	return objectAt(t, groups[index])["key"]
}

func TestCallsStatsAgainstTheRealLedger(t *testing.T) {
	w := statsAfterOneCall(t)
	status, body := w.get(t, "/admin/v1/calls/stats?period=all")
	total := objectAt(t, body["total"])
	if status != 200 || total["calls"] != float64(1) || objectAt(t, total["segments"])["first_try"] != float64(1) || objectAt(t, total["outcomes"])["success"] != float64(1) {
		t.Fatalf("stats %d %v", status, body)
	}
	if _, present := body["groups"]; present || len(listAt(t, body["buckets"])) != 1 {
		t.Fatalf("shape %v", body)
	}
	for dimension, want := range map[string]any{"project": "none", "model": "m", "account": "a", "adapter": "openai-compat", "outcome": "success", "key_id": "test", "category": nil, "code": nil} {
		status, body := w.get(t, "/admin/v1/calls/stats?period=all&dimension="+dimension)
		groups, _ := body["groups"].([]any)
		if status != 200 || len(groups) != 1 {
			t.Fatalf("%s: %d %v", dimension, status, body)
		}
		if got := groupKey(t, body, 0); got != want {
			t.Fatalf("%s: key %v want %v", dimension, got, want)
		}
		if objectAt(t, groups[0])["calls"] != float64(1) {
			t.Fatalf("%s: group %v", dimension, groups[0])
		}
	}
}

func TestCallsStatsMissingCodeIsNotTheLiteralNone(t *testing.T) {
	w := statsAfterOneCall(t)
	for query, want := range map[string]float64{"code_missing=true": 1, "code=none": 0, "key_id=none": 0, "model=none": 0, "policy=none": 0} {
		status, body := w.get(t, "/admin/v1/calls/stats?period=all&"+query)
		if status != 200 || objectAt(t, body["total"])["calls"] != want {
			t.Fatalf("%s: %d %v", query, status, body["total"])
		}
	}
}

func TestCallsStatsAgreeWithTheListTotal(t *testing.T) {
	w := statsAfterOneCall(t)
	_, list := w.get(t, "/admin/v1/calls?period=all&outcome=success")
	_, stats := w.get(t, "/admin/v1/calls/stats?period=all&outcome=success")
	if list["total"] != objectAt(t, stats["total"])["calls"] {
		t.Fatalf("list total %v, stats calls %v", list["total"], objectAt(t, stats["total"])["calls"])
	}
}

func seedRecords(t *testing.T, records ...contract.Record) func(dir string) {
	t.Helper()
	return func(dir string) {
		day := records[0].At.Local().Format("2006-01-02")
		var lines []byte
		for _, r := range records {
			line, err := json.Marshal(map[string]any{"version": 1, "record": r})
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, append(line, '\n')...)
		}
		if err := os.WriteFile(filepath.Join(dir, day+".jsonl"), lines, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func seededRecord(id string, at time.Time, edit func(*contract.CallRecord)) contract.Record {
	call := &contract.CallRecord{
		Start: at.Add(-time.Second), Model: "m", CallKind: "chat", Stop: contract.CallStopAnswered,
		Attempts: []contract.AttemptRecord{{Seq: 1, Account: "a", Adapter: "openai-compat", Model: "m", Start: at.Add(-time.Second), End: contract.AttemptSuccess, Next: contract.NextAnswered}},
	}
	edit(call)
	return contract.Record{Kind: contract.RecordCallEnd, At: at, CallID: id, ProcessStart: at.Add(-time.Hour), Status: 200, Outcome: contract.OutcomeSuccess, Call: call}
}

func TestCallsStatsKeepMissingValuesApartFromLiteralNoneEndToEnd(t *testing.T) {
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	bare := seededRecord("1", at, func(c *contract.CallRecord) { c.Model = "" })
	literal := seededRecord("2", at.Add(time.Second), func(c *contract.CallRecord) {
		c.Project, c.KeyID, c.Model, c.Policy, c.Code = "none", "none", "none", "none", "none"
	})
	w := newCallsWorld(t, true, seedRecords(t, bare, literal))
	deadline := time.Now().Add(20 * time.Second)
	for {
		if status, body := w.get(t, "/admin/v1/calls?period=all"); status == 200 && body["total"] == float64(2) {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the seeded calls never reached the ledger: %d %v", status, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, dimension := range []string{"key_id", "model", "policy", "code"} {
		status, body := w.get(t, "/admin/v1/calls/stats?period=all&dimension="+dimension)
		groups := listAt(t, body["groups"])
		if status != 200 || len(groups) != 2 || objectAt(t, groups[0])["key"] != nil || objectAt(t, groups[1])["key"] != "none" {
			t.Fatalf("%s: %d %v", dimension, status, body["groups"])
		}
		for _, g := range groups {
			if objectAt(t, g)["calls"] != float64(1) {
				t.Fatalf("%s: group %v", dimension, g)
			}
		}
	}
	_, projects := w.get(t, "/admin/v1/calls/stats?period=all&dimension=project")
	if groups := listAt(t, projects["groups"]); len(groups) != 1 || objectAt(t, groups[0])["key"] != "none" || objectAt(t, groups[0])["calls"] != float64(2) {
		t.Fatalf("project groups %v", projects["groups"])
	}
	for query, want := range map[string]float64{"code_missing=true": 1, "code=none": 1, "key_id=none": 1, "model=none": 1, "policy=none": 1, "code=absent": 0} {
		_, list := w.get(t, "/admin/v1/calls?period=all&offset=100&"+query)
		_, stats := w.get(t, "/admin/v1/calls/stats?period=all&"+query)
		if list["total"] != want || objectAt(t, stats["total"])["calls"] != want {
			t.Fatalf("%s: list total %v, stats calls %v, want %v", query, list["total"], objectAt(t, stats["total"])["calls"], want)
		}
	}
}
