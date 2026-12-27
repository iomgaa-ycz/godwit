package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type processObserver struct {
	mu      sync.Mutex
	records []contract.Record
}

var processProbe processObserver

func (o *processObserver) ObserveRecord(_ context.Context, r contract.Record) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.records = append(o.records, r)
}

func init() {
	contract.Register(contract.Manifest{ID: "process-record-test", Slots: []string{"observer"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().RecordObserver(c.ID(), &processProbe)
		if err != nil {
			return fmt.Errorf("register process observer: %w", err)
		}
		return nil
	}})
}

func TestHostProcessRecordsSurroundCalls(t *testing.T) {
	processProbe.mu.Lock()
	processProbe.records = nil
	processProbe.mu.Unlock()
	u, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: process-record-test\n", map[string]string{"a1": accountFile(u.URL)})
	run := start(t, d.config)
	addr := run.started(t)
	if status, _, err := postChat(addr); err != nil || status != http.StatusOK {
		t.Fatalf("call %d %v", status, err)
	}
	if err := run.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	processProbe.mu.Lock()
	records := slices.Clone(processProbe.records)
	processProbe.mu.Unlock()
	if len(records) < 3 || records[0].Kind != contract.RecordProcess || records[0].Process.Phase != contract.ProcessStarted || records[len(records)-1].Kind != contract.RecordProcess || records[len(records)-1].Process.Phase != contract.ProcessStopped || !records[len(records)-1].Process.Drained {
		t.Fatalf("records %+v", records)
	}
	var ends int
	for _, rec := range records {
		if rec.Kind == contract.RecordCallEnd {
			ends++
			if rec.ProcessStart != records[0].ProcessStart || rec.At.Before(records[0].At) || rec.At.After(records[len(records)-1].At) {
				t.Fatalf("call timing %+v", rec)
			}
		}
		if rec.Kind == contract.RecordProcess && (rec.Process.Version != version || rec.ProcessStart != records[0].ProcessStart) {
			t.Fatalf("process identity %+v", rec)
		}
	}
	if ends != 1 {
		t.Fatalf("call ends=%d", ends)
	}
}
