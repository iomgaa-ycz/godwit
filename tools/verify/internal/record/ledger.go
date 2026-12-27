package record

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"
)

type LedgerRecord struct {
	Kind          string         `json:"Kind"`
	At            time.Time      `json:"At"`
	CallID        string         `json:"CallID"`
	Seq           int            `json:"Seq"`
	AccountID     string         `json:"AccountID"`
	Category      string         `json:"Category"`
	Outcome       string         `json:"Outcome"`
	Status        int            `json:"Status"`
	Call          *LedgerCall    `json:"Call"`
	AccountChange *LedgerChange  `json:"AccountChange"`
	Process       *LedgerProcess `json:"Process"`
}

type LedgerCall struct {
	Start           time.Time       `json:"Start"`
	Project         string          `json:"Project"`
	KeyID           string          `json:"KeyID"`
	Session         string          `json:"Session"`
	Model           string          `json:"Model"`
	Protocol        string          `json:"Protocol"`
	Ingress         string          `json:"Ingress"`
	Stream          bool            `json:"Stream"`
	Policy          string          `json:"Policy"`
	Deadline        time.Duration   `json:"Deadline"`
	DeadlineSource  string          `json:"DeadlineSource"`
	Reason          string          `json:"Reason"`
	Code            string          `json:"Code"`
	Message         string          `json:"Message"`
	Stop            string          `json:"Stop"`
	RetryAfter      time.Duration   `json:"RetryAfter"`
	Released        time.Time       `json:"Released"`
	Keepalives      int             `json:"Keepalives"`
	Attempts        []LedgerAttempt `json:"Attempts"`
	Waits           []LedgerWait    `json:"Waits"`
	Skips           []LedgerSkip    `json:"Skips"`
	OmittedAttempts int             `json:"OmittedAttempts"`
	OmittedWaits    int             `json:"OmittedWaits"`
	OmittedSkips    int             `json:"OmittedSkips"`
}

type LedgerAttempt struct {
	Seq           int           `json:"Seq"`
	Round         int           `json:"Round"`
	Sub           bool          `json:"Sub"`
	Continues     int           `json:"Continues"`
	Account       string        `json:"Account"`
	Adapter       string        `json:"Adapter"`
	Admission     string        `json:"Admission"`
	AdmissionWait time.Duration `json:"AdmissionWait"`
	Start         time.Time     `json:"Start"`
	Sent          bool          `json:"Sent"`
	FirstEvent    time.Duration `json:"FirstEvent"`
	Generation    time.Duration `json:"Generation"`
	Reasks        int           `json:"Reasks"`
	End           string        `json:"End"`
	StopReason    string        `json:"StopReason"`
	Status        int           `json:"Status"`
	Category      string        `json:"Category"`
	Probe         bool          `json:"Probe"`
	Next          string        `json:"Next"`
	RequestID     string        `json:"RequestID"`
	Error         string        `json:"Error"`
}

type LedgerWait struct {
	Stage    string        `json:"Stage"`
	Account  string        `json:"Account"`
	Seq      int           `json:"Seq"`
	Start    time.Time     `json:"Start"`
	Duration time.Duration `json:"Duration"`
}

func (w LedgerWait) End() time.Time { return w.Start.Add(w.Duration) }

type LedgerSkip struct {
	Round   int       `json:"Round"`
	Account string    `json:"Account"`
	Model   string    `json:"Model"`
	Reason  string    `json:"Reason"`
	Cause   string    `json:"Cause"`
	Until   time.Time `json:"Until"`
}

type LedgerChange struct {
	Transition string    `json:"Transition"`
	Order      uint64    `json:"Order"`
	Model      string    `json:"Model"`
	Until      time.Time `json:"Until"`
	Reason     string    `json:"Reason"`
	Cause      string    `json:"Cause"`
}

type LedgerProcess struct {
	Phase   string `json:"Phase"`
	Version string `json:"Version"`
	Drained bool   `json:"Drained"`
}

type envelope struct {
	Version int          `json:"version"`
	Record  LedgerRecord `json:"record"`
}

const sourcePrefix = ".ledger-source-"

func ReadLedger(root *os.Root, dir string) ([]LedgerRecord, error) {
	sub, err := root.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open ledger dir %s: %w", dir, err)
	}
	defer func() { _ = sub.Close() }()
	entries, err := fs.ReadDir(sub.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("read ledger dir %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasSuffix(n, ".jsonl") || strings.HasSuffix(n, ".jsonl.gz") || strings.HasPrefix(n, sourcePrefix) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	packed := map[string]bool{}
	for _, n := range names {
		if day, ok := strings.CutSuffix(n, ".jsonl.gz"); ok {
			source, err := lastPackedSource(sub, n)
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(source, sourcePrefix+day+"-") {
				packed[source] = true
			}
		}
	}
	var out []LedgerRecord
	for _, n := range names {
		if strings.HasPrefix(n, sourcePrefix) && packed[n] {
			continue
		}
		recs, err := readLedgerFile(sub, n)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	return out, nil
}

func lastPackedSource(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", fmt.Errorf("open ledger archive %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	rd := bufio.NewReader(f)
	last := ""
	for {
		z, err := gzip.NewReader(rd)
		if errors.Is(err, io.EOF) {
			return last, nil
		}
		if err != nil {
			return "", fmt.Errorf("open ledger archive member in %s: %w", name, err)
		}
		z.Multistream(false)
		var marker struct{ Source string }
		if z.Comment == "" || json.Unmarshal([]byte(z.Comment), &marker) != nil {
			marker.Source = ""
		}
		last = marker.Source
		if _, err := io.Copy(io.Discard, io.LimitReader(z, 1<<34)); err != nil {
			return "", fmt.Errorf("read ledger archive member in %s: %w", name, err)
		}
	}
}

func readLedgerFile(root *os.Root, path string) ([]LedgerRecord, error) {
	f, err := root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open ledger file %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	var rd io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		z, err := gzip.NewReader(f)
		if err != nil {
			return nil, fmt.Errorf("open gzip ledger file %s: %w", path, err)
		}
		defer func() { _ = z.Close() }()
		rd = z
	}
	lines, err := decodeLines[json.RawMessage](rd, path)
	if err != nil {
		return nil, err
	}
	out := make([]LedgerRecord, 0, len(lines))
	for _, line := range lines {
		var e envelope
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("decode ledger %s record %d: %w", path, len(out)+1, err)
		}
		if e.Version != 1 || e.Record.Kind == "" || (e.Record.Kind == "call_end" && e.Record.Call == nil) || (e.Record.Kind == "account_change" && e.Record.AccountChange == nil) {
			return nil, fmt.Errorf("incomplete or unsupported ledger %s record %d", path, len(out)+1)
		}
		out = append(out, e.Record)
	}
	return out, nil
}
