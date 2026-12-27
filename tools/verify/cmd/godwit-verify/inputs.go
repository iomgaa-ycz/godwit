package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/report"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/scenario"
)

type runData struct {
	sc      scenario.Scenario
	meta    report.Meta
	in      check.Input
	notes   []record.Event
	samples []record.Sample
}

type legacyMeta struct {
	Started time.Time `json:"started"`
}

func loadRun(root *os.Root, legacy bool) (*runData, error) {
	raw, err := root.ReadFile("scenario.json")
	if err != nil {
		return nil, fmt.Errorf("read scenario.json: %w", err)
	}
	var sc scenario.Scenario
	if err := json.Unmarshal(raw, &sc); err != nil {
		return nil, fmt.Errorf("decode scenario.json: %w", err)
	}
	if err := report.Validate(sc.Name, sc.Expect, sc.Reproduce, sc.Inapplicable); err != nil {
		return nil, fmt.Errorf("scenario.json: %w", err)
	}
	if !legacy {
		if err := trusted(raw, sc); err != nil {
			return nil, err
		}
	}
	meta, err := record.ReadJSON[report.Meta](root, "meta.json")
	if err != nil {
		return nil, err
	}
	if !legacy && (meta.Scene != sc.Name || meta.Seed != sc.Seed || meta.Ingress != sc.Ingress || meta.PlannedLoad != sc.Duration) {
		return nil, fmt.Errorf("meta.json describes %s/%s seed %d planned %s, scenario.json %s/%s seed %d lasting %s", meta.Scene, meta.Ingress, meta.Seed, meta.PlannedLoad, sc.Name, sc.Ingress, sc.Seed, sc.Duration)
	}
	if meta.Started.IsZero() && legacy {
		old, err := record.ReadJSON[legacyMeta](root, "meta.json")
		if err != nil {
			return nil, err
		}
		meta.Started = old.Started
	}
	if meta.Started.IsZero() {
		return nil, errors.New("meta.json: no load start time")
	}
	stop, err := record.ReadJSON[check.Shutdown](root, "shutdown.json")
	if err != nil {
		return nil, err
	}
	rd := &runData{sc: sc, meta: meta}
	in := sc.Input()
	in.StartWall, in.Shutdown, in.Legacy = meta.Started, stop, legacy
	in.RunID, in.Isolation, in.CutoffNS = meta.RunID, meta.Isolation, meta.CutoffNS
	if in.Intents, err = record.Read[record.Intent](root, "intents.jsonl"); err != nil && (!legacy || !errors.Is(err, fs.ErrNotExist)) {
		return nil, err
	}
	if in.Client, err = record.Read[record.Client](root, "client.jsonl"); err != nil {
		return nil, err
	}
	if in.Upstream, err = record.Read[record.Upstream](root, "upstream.jsonl"); err != nil {
		return nil, err
	}
	events, err := record.Read[record.Event](root, "events.jsonl")
	if err != nil {
		return nil, err
	}
	if in.Outbound, err = record.Read[record.Outbound](root, "outbound.jsonl"); err != nil {
		return nil, err
	}
	if rd.samples, err = record.Read[record.Sample](root, "samples.jsonl"); err != nil {
		return nil, err
	}
	if in.Ledger, err = record.ReadLedger(root, "data/ledger"); err != nil {
		return nil, fmt.Errorf("read the ledger: %w", err)
	}
	for _, e := range events {
		if e.Kind == "note" || e.Kind == "stop" {
			rd.notes = append(rd.notes, e)
		} else {
			in.Events = append(in.Events, e)
		}
	}
	rd.in = in
	return rd, nil
}

func trusted(raw []byte, sc scenario.Scenario) error {
	want, err := scenario.Rebuild(sc)
	if err != nil {
		return fmt.Errorf("scenario.json: %w", err)
	}
	b, err := scenario.Canonical(want)
	if err != nil {
		return fmt.Errorf("scenario.json: %w", err)
	}
	if !bytes.Equal(raw, b) {
		return fmt.Errorf("scenario.json differs from scene %s for ingress %s as this checker defines it: its rules are not trusted", sc.Name, sc.Ingress)
	}
	return nil
}
