package record

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"strings"
	"testing"
)

func tempRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestReadRejectsTruncatedAndUndecodableLines(t *testing.T) {
	root := tempRoot(t)
	for name, body := range map[string]string{"cut.jsonl": "{\"t_ns\":1}\n{\"t_ns\":2", "bad.jsonl": "{\"t_ns\":1}\nnot json\n"} {
		if err := root.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Read[Event](root, "cut.jsonl"); err == nil || !strings.Contains(err.Error(), "line 2 is truncated") {
		t.Fatalf("truncated: %v", err)
	}
	if _, err := Read[Event](root, "bad.jsonl"); err == nil || !strings.Contains(err.Error(), "decode bad.jsonl line 2") {
		t.Fatalf("undecodable: %v", err)
	}
	if _, err := Read[Event](root, "absent.jsonl"); err == nil {
		t.Fatal("absent file read without error")
	}
}

func TestWriterKeepsItsFirstErrorAndCountsLateRecords(t *testing.T) {
	root := tempRoot(t)
	w, err := Create(root, "events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	w.Put(Event{Kind: "note"})
	w.Put(func() {})
	w.Put(Event{Kind: "after"})
	if err := w.Close(); err == nil || !strings.Contains(err.Error(), "encode record") {
		t.Fatalf("close after a marshal failure: %v", err)
	}
	w.Put(Event{Kind: "late"})
	if w.Late() != 1 {
		t.Fatalf("late %d", w.Late())
	}
	if err := w.Close(); !errors.Is(err, ErrClosed) {
		t.Fatalf("second close: %v", err)
	}
	if _, err := Create(root, "events.jsonl"); err == nil {
		t.Fatal("an existing record file was opened again")
	}

	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("no /dev/full")
	}
	w = NewWriter(full)
	w.Put(Event{Detail: strings.Repeat("x", 1<<17)})
	w.Put(Event{Kind: "dropped"})
	if err := w.Close(); err == nil || !strings.Contains(err.Error(), "write /dev/full: write /dev/full") {
		t.Fatalf("close after a failed write: %v", err)
	}
	full, err = os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	w = NewWriter(full)
	w.Put(func() {})
	w.Put(Event{Detail: strings.Repeat("x", 1<<17)})
	if err := w.Close(); err == nil || !strings.Contains(err.Error(), "encode record") {
		t.Fatalf("the first error was not kept: %v", err)
	}
}

func TestWriteJSONNeverOverwrites(t *testing.T) {
	root := tempRoot(t)
	if err := WriteJSON(root, "check.json", map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(root, "check.json", map[string]int{"a": 2}); err == nil {
		t.Fatal("a stored verdict was overwritten")
	}
	got, err := ReadJSON[map[string]int](root, "check.json")
	if err != nil || got["a"] != 1 {
		t.Fatalf("stored %v %v", got, err)
	}
}

const goodRecord = `{"version":1,"record":{"Kind":"call_end","CallID":"c1","Call":{"Project":"p"}}}` + "\n"

func ledgerDir(t *testing.T, files map[string][]byte) *os.Root {
	t.Helper()
	root := tempRoot(t)
	if err := root.MkdirAll("data/ledger", 0o700); err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		if err := root.WriteFile("data/ledger/"+name, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestReadLedgerRejectsInvalidEnvelopes(t *testing.T) {
	cases := map[string]string{
		"not json":                      "{\n",
		"unsupported version":           `{"version":2,"record":{"Kind":"process"}}` + "\n",
		"no kind":                       `{"version":1,"record":{}}` + "\n",
		"call end without call":         `{"version":1,"record":{"Kind":"call_end","CallID":"c1"}}` + "\n",
		"account change without change": `{"version":1,"record":{"Kind":"account_change","AccountID":"q1"}}` + "\n",
		"truncated":                     strings.TrimSuffix(goodRecord, "\n"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			root := ledgerDir(t, map[string][]byte{"2026-12-25.jsonl": []byte(goodRecord + body)})
			if _, err := ReadLedger(root, "data/ledger"); err == nil {
				t.Fatal("invalid ledger accepted")
			}
		})
	}
	root := ledgerDir(t, map[string][]byte{"2026-12-25.jsonl": []byte(goodRecord)})
	if recs, err := ReadLedger(root, "data/ledger"); err != nil || len(recs) != 1 || recs[0].Call.Project != "p" {
		t.Fatalf("valid ledger: %v %v", recs, err)
	}
}

func member(t *testing.T, comment, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Comment = comment
	if _, err := z.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReadLedgerSkipsOnlyTheSourceTheLastArchiveMemberNames(t *testing.T) {
	source := ".ledger-source-2026-12-25-a"
	other := ".ledger-source-2026-12-24-b"
	archive := append(member(t, `{"Source":"`+other+`"}`, goodRecord), member(t, `{"Source":"`+source+`"}`, goodRecord)...)
	root := ledgerDir(t, map[string][]byte{"2026-12-25.jsonl.gz": archive, source: []byte(goodRecord), other: []byte(goodRecord)})
	recs, err := ReadLedger(root, "data/ledger")
	if err != nil || len(recs) != 3 {
		t.Fatalf("records %d %v, want 2 archived plus the unpacked source of another day", len(recs), err)
	}

	archive = append(member(t, `{"Source":"`+source+`"}`, goodRecord), member(t, `{"Source":"`+other+`"}`, goodRecord)...)
	root = ledgerDir(t, map[string][]byte{"2026-12-25.jsonl.gz": archive, source: []byte(goodRecord), other: []byte(goodRecord)})
	if recs, err = ReadLedger(root, "data/ledger"); err != nil || len(recs) != 4 {
		t.Fatalf("records %d %v, want a source of another day read although the last member names it", len(recs), err)
	}

	archive = append(member(t, `{"Source":"`+source+`"}`, goodRecord), member(t, "", goodRecord)...)
	root = ledgerDir(t, map[string][]byte{"2026-12-25.jsonl.gz": archive, source: []byte(goodRecord)})
	if recs, err = ReadLedger(root, "data/ledger"); err != nil || len(recs) != 3 {
		t.Fatalf("records %d %v, want the source counted when the last member names none", len(recs), err)
	}

	root = ledgerDir(t, map[string][]byte{"2026-12-25.jsonl.gz": member(t, "not json", goodRecord)})
	if recs, err = ReadLedger(root, "data/ledger"); err != nil || len(recs) != 1 {
		t.Fatalf("records %d %v with an unreadable marker", len(recs), err)
	}
}
