package contract

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestMarkBitsFollowMarkOrder(t *testing.T) {
	marks := []FailureMark{MarkPushback, MarkUnreached, MarkSkipAdapter, MarkEmptyReply, MarkRefused}
	bits := []uint8{MarkBitPushback, MarkBitUnreached, MarkBitSkipAdapter, MarkBitEmptyReply, MarkBitRefused}
	want := []uint8{1, 2, 4, 8, 16}
	for i, bit := range bits {
		if bit != want[i] {
			t.Fatalf("bit %d of %s is %d, want %d", i, marks[i], bit, want[i])
		}
	}
	var all uint8
	for _, bit := range bits {
		if all&bit != 0 {
			t.Fatalf("bit %d repeats", bit)
		}
		all |= bit
	}
	if all != 31 {
		t.Fatalf("all marks %d, want 31", all)
	}
}

func TestSummaryShapesAreExactlyTheDeclaredOnes(t *testing.T) {
	record := CallRecord{
		Stats: &CallStats{Version: 1, FailedAttempts: 2, BlockedFailures: 2, Switches: 1, QueuedNS: 3, WaitedNS: 4},
		Summaries: &CallSummaries{
			Version: 1,
			Attempts: AttemptSummary{
				Buckets: []AttemptBucket{{
					Account: "a", Adapter: "up", Model: "m", Category: Transient, Admission: AdmissionQueued,
					End: AttemptFailure, StopReason: StopWatchdog, Marks: MarkBitPushback | MarkBitRefused,
					Status: 429, Count: 2, FirstSeq: 3, LastSeq: 9, FirstAt: time.Unix(1, 0).UTC(), LastAt: time.Unix(2, 0).UTC(), Truncated: true,
				}},
				Overflow:            AttemptOverflow{Count: 5, Failed: 2, FirstAt: time.Unix(3, 0).UTC(), LastAt: time.Unix(4, 0).UTC()},
				Triggers:            []TriggerRef{{Seq: 7, Account: "a", Model: "m", Start: time.Unix(5, 0).UTC(), Truncated: true}},
				TriggerOverflow:     1,
				Slowest:             []SlowCandidate{{Seq: 8, Account: "a", Model: "m", Start: time.Unix(6, 0).UTC(), Truncated: true, FirstEventNS: 11, End: AttemptStopped, StopReason: StopWatchdog}},
				SlowestOverflow:     2,
				SlowestDroppedMaxNS: 12,
				Watchdog:            []SlowCandidate{{Seq: 9, Account: "a", Model: "m", Start: time.Unix(7, 0).UTC(), FirstEventNS: 0, End: AttemptStopped, StopReason: StopWatchdog}},
				WatchdogOverflow:    3,
			},
			Skips: SkipSummary{
				Buckets:  []SkipBucket{{Round: 1, Account: "a", Reason: SkipCooling, Cause: "quota", Count: 4, UntilMin: time.Unix(8, 0).UTC(), UntilMax: time.Unix(9, 0).UTC(), Truncated: true}},
				Overflow: SkipOverflow{Count: 6, UntilMin: time.Unix(10, 0).UTC(), UntilMax: time.Unix(11, 0).UTC()},
			},
			Waits: WaitSummary{
				Buckets:  []WaitBucket{{Stage: WaitRound, Account: "a", Count: 7, TotalNS: 13, MaxNS: 14, FirstAt: time.Unix(12, 0).UTC(), LastAt: time.Unix(13, 0).UTC(), Truncated: true}},
				Overflow: WaitOverflow{Stages: []WaitStageTotal{{Stage: WaitContinuation, Count: 8, TotalNS: 15, MaxNS: 16}}},
			},
		},
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var back CallRecord
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, record) {
		t.Fatalf("round trip\n got %+v\nwant %+v", back, record)
	}
	for _, name := range []string{"Stats", "Summaries"} {
		if _, ok := reflect.TypeOf(record).FieldByName(name); !ok {
			t.Fatalf("CallRecord lacks %s", name)
		}
	}
	for _, name := range []string{"MinNS"} {
		if _, ok := reflect.TypeOf(WaitBucket{}).FieldByName(name); ok {
			t.Fatalf("WaitBucket has %s", name)
		}
	}
	for _, name := range []string{"MaxFirstEventNS"} {
		if _, ok := reflect.TypeOf(AttemptOverflow{}).FieldByName(name); ok {
			t.Fatalf("AttemptOverflow has %s", name)
		}
	}
	if _, ok := reflect.TypeOf(AttemptBucket{}).FieldByName("Failed"); ok {
		t.Fatal("AttemptBucket has Failed")
	}
}

func TestCallRecordWithoutStatsStaysHistorical(t *testing.T) {
	data, err := json.Marshal(CallRecord{OmittedAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	var back CallRecord
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Stats != nil || back.Summaries != nil || back.OmittedAttempts != 3 {
		t.Fatalf("historical record %+v", back)
	}
}
