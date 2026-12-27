package ledgerapi

import (
	"fmt"
	"time"
)

type SlowFirstTokenConfig struct {
	Enabled   bool
	Threshold time.Duration
}

type EventBudget struct {
	Records      int
	Fragments    int
	Associations int
	Summaries    int
	Inflight     int
	DetailItems  int
	Edges        int
	Hits         int
	Groups       int
	OutputBytes  int
}

type EventConfig struct {
	SlowFirstToken SlowFirstTokenConfig
	MergeGap       time.Duration
	InFlight       bool
	Budget         EventBudget
}

func DefaultEventConfig() EventConfig {
	return EventConfig{
		SlowFirstToken: SlowFirstTokenConfig{Enabled: true, Threshold: 60 * time.Second},
		MergeGap:       5 * time.Minute,
		InFlight:       true,
		Budget: EventBudget{
			Records:      5000000,
			Fragments:    500000,
			Associations: 1000000,
			Summaries:    2000000,
			Inflight:     50000,
			DetailItems:  20000000,
			Edges:        50000000,
			Hits:         5000000,
			Groups:       200000,
			OutputBytes:  8388608,
		},
	}
}

func (c EventConfig) Validate() error {
	if c.SlowFirstToken.Threshold <= 0 {
		return fmt.Errorf("events: slow_first_token.threshold %v must be positive", c.SlowFirstToken.Threshold)
	}
	if c.MergeGap < 0 {
		return fmt.Errorf("events: merge_gap %v must not be negative", c.MergeGap)
	}
	b := c.Budget
	for _, item := range []struct {
		name  string
		value int
	}{
		{"records", b.Records},
		{"fragments", b.Fragments},
		{"associations", b.Associations},
		{"summaries", b.Summaries},
		{"inflight", b.Inflight},
		{"detail_items", b.DetailItems},
		{"edges", b.Edges},
		{"hits", b.Hits},
		{"groups", b.Groups},
		{"output_bytes", b.OutputBytes},
	} {
		if item.value <= 0 {
			return fmt.Errorf("events: budget.%s %d must be positive", item.name, item.value)
		}
	}
	return nil
}
