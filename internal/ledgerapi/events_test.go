package ledgerapi

import (
	"testing"
	"time"
)

func TestDefaultEventConfigIsValidAndComplete(t *testing.T) {
	c := DefaultEventConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	want := EventConfig{
		SlowFirstToken: SlowFirstTokenConfig{Enabled: true, Threshold: time.Minute},
		MergeGap:       5 * time.Minute,
		InFlight:       true,
		Budget: EventBudget{
			Records: 5000000, Fragments: 500000, Associations: 1000000, Summaries: 2000000, Inflight: 50000,
			DetailItems: 20000000, Edges: 50000000, Hits: 5000000, Groups: 200000, OutputBytes: 8388608,
		},
	}
	if c != want {
		t.Fatalf("defaults %+v, want %+v", c, want)
	}
}

func TestEventConfigValidateIsFailClosed(t *testing.T) {
	mutate := func(f func(*EventConfig)) EventConfig {
		c := DefaultEventConfig()
		f(&c)
		return c
	}
	for name, c := range map[string]EventConfig{
		"zero value":            {},
		"threshold only":        {SlowFirstToken: SlowFirstTokenConfig{Enabled: true, Threshold: time.Minute}},
		"zero threshold":        mutate(func(c *EventConfig) { c.SlowFirstToken.Threshold = 0 }),
		"negative threshold":    mutate(func(c *EventConfig) { c.SlowFirstToken.Threshold = -time.Second }),
		"negative merge gap":    mutate(func(c *EventConfig) { c.MergeGap = -time.Nanosecond }),
		"zero records":          mutate(func(c *EventConfig) { c.Budget.Records = 0 }),
		"zero fragments":        mutate(func(c *EventConfig) { c.Budget.Fragments = 0 }),
		"zero associations":     mutate(func(c *EventConfig) { c.Budget.Associations = 0 }),
		"zero summaries":        mutate(func(c *EventConfig) { c.Budget.Summaries = 0 }),
		"zero inflight":         mutate(func(c *EventConfig) { c.Budget.Inflight = 0 }),
		"zero detail items":     mutate(func(c *EventConfig) { c.Budget.DetailItems = 0 }),
		"zero edges":            mutate(func(c *EventConfig) { c.Budget.Edges = 0 }),
		"zero hits":             mutate(func(c *EventConfig) { c.Budget.Hits = 0 }),
		"zero groups":           mutate(func(c *EventConfig) { c.Budget.Groups = 0 }),
		"negative output bytes": mutate(func(c *EventConfig) { c.Budget.OutputBytes = -1 }),
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, c := range map[string]EventConfig{
		"no merging":      mutate(func(c *EventConfig) { c.MergeGap = 0 }),
		"slow disabled":   mutate(func(c *EventConfig) { c.SlowFirstToken.Enabled = false }),
		"in flight false": mutate(func(c *EventConfig) { c.InFlight = false }),
	} {
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
