package ledger

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func viewOf(t *testing.T, s ledgerapi.Summary) callView {
	t.Helper()
	f, err := projectCalls([]ledgerapi.Summary{s}, false)
	if err != nil {
		t.Fatal(err)
	}
	return f.view(0, -1)
}

func (b *block) rows() ([]ledgerapi.Summary, error) {
	r := flate.NewReader(bytes.NewReader(b.data))
	var rows []ledgerapi.Summary
	err := json.NewDecoder(r).Decode(&rows)
	if err = errorsJoinClose(err, r); err != nil {
		return nil, fmt.Errorf("ledger: decode index block: %w", err)
	}
	return rows, nil
}

func (v snapshot) summaries(w ledgerapi.Window) ([]ledgerapi.Summary, error) {
	var out []ledgerapi.Summary
	add := func(rows []ledgerapi.Summary) {
		for _, r := range rows {
			if v.visible(r) && inWindow(r.Record.At, w) {
				out = append(out, r)
			}
		}
	}
	for _, b := range v.blocks {
		if (!w.From.IsZero() && b.last.Before(w.From)) || (!w.Until.IsZero() && !b.first.Before(w.Until)) {
			continue
		}
		rows, err := b.rows()
		if err != nil {
			return nil, err
		}
		add(rows)
	}
	add(v.tail)
	return out, nil
}
