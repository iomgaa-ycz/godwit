package config

import (
	"encoding/base64"
	"errors"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const maxEventsMergeDepth = 32

var errEventsResolved = errors.New("events: the resolved configuration is not valid")

type leafKind int

const (
	leafBool leafKind = iota
	leafThreshold
	leafGap
	leafBudget
)

type leafValue struct {
	b bool
	d time.Duration
	n int
}

func badEvents(n *yaml.Node, path, rule string) error {
	return invalidf(reasonEvents, n.Line, "%s (line %d) %s", path, n.Line, rule)
}

func badEventsResolved() error {
	return invalid(reasonEvents, 0, errEventsResolved)
}

func checkEventsResolved(c ledgerapi.EventConfig) error {
	if c.Validate() != nil {
		return badEventsResolved()
	}
	return nil
}

func parseEvents(raw []byte, node yaml.Node) (ledgerapi.EventConfig, error) {
	if err := scanRoot(raw); err != nil {
		return ledgerapi.EventConfig{}, err
	}
	c := ledgerapi.DefaultEventConfig()
	if node.Kind != 0 {
		if err := fillEvents(&c, &node); err != nil {
			return ledgerapi.EventConfig{}, err
		}
	}
	if err := checkEventsResolved(c); err != nil {
		return ledgerapi.EventConfig{}, err
	}
	return c, nil
}

func isEventMap(n *yaml.Node) bool {
	return n.Kind == yaml.MappingNode && n.ShortTag() == "!!map"
}

func fillEvents(c *ledgerapi.EventConfig, n *yaml.Node) error {
	if !isEventMap(n) {
		return badEvents(n, "events", "must be a mapping")
	}
	if err := scanSubtree(n); err != nil {
		return err
	}
	return eachKey(n, "events", map[string]func(*yaml.Node) error{
		"slow_first_token": func(v *yaml.Node) error { return fillSlowFirstToken(&c.SlowFirstToken, v) },
		"merge_gap": func(v *yaml.Node) error {
			return leaf(v, "events.merge_gap", leafGap, func(lv leafValue) { c.MergeGap = lv.d })
		},
		"running": func(v *yaml.Node) error {
			return leaf(v, "events.running", leafBool, func(lv leafValue) { c.InFlight = lv.b })
		},
		"budget": func(v *yaml.Node) error { return fillBudget(&c.Budget, v) },
	})
}

func fillSlowFirstToken(s *ledgerapi.SlowFirstTokenConfig, n *yaml.Node) error {
	if !isEventMap(n) {
		return badEvents(n, "events.slow_first_token", "must be a mapping")
	}
	return eachKey(n, "events.slow_first_token", map[string]func(*yaml.Node) error{
		"enabled": func(v *yaml.Node) error {
			return leaf(v, "events.slow_first_token.enabled", leafBool, func(lv leafValue) { s.Enabled = lv.b })
		},
		"threshold": func(v *yaml.Node) error {
			return leaf(v, "events.slow_first_token.threshold", leafThreshold, func(lv leafValue) { s.Threshold = lv.d })
		},
	})
}

func fillBudget(b *ledgerapi.EventBudget, n *yaml.Node) error {
	if !isEventMap(n) {
		return badEvents(n, "events.budget", "must be a mapping")
	}
	slots := map[string]*int{
		"records": &b.Records, "fragments": &b.Fragments, "associations": &b.Associations,
		"summaries": &b.Summaries, "inflight": &b.Inflight, "detail_items": &b.DetailItems,
		"edges": &b.Edges, "hits": &b.Hits, "groups": &b.Groups, "output_bytes": &b.OutputBytes,
	}
	handlers := make(map[string]func(*yaml.Node) error, len(slots))
	for key, slot := range slots {
		handlers[key] = func(v *yaml.Node) error {
			return leaf(v, "events.budget."+key, leafBudget, func(lv leafValue) { *slot = lv.n })
		}
	}
	return eachKey(n, "events.budget", handlers)
}

func eachKey(n *yaml.Node, path string, handlers map[string]func(*yaml.Node) error) error {
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
			return badEvents(k, path, "has a key that is not a plain string")
		}
		handle, known := handlers[k.Value]
		if !known {
			return badEvents(k, path, "has an unknown key")
		}
		if seen[k.Value] {
			return badEvents(k, path, "has a key written twice")
		}
		seen[k.Value] = true
		if err := handle(v); err != nil {
			return err
		}
	}
	return nil
}

func scanSubtree(n *yaml.Node) error {
	if n.Anchor != "" {
		return badEvents(n, "events", "must not use anchors")
	}
	if n.Kind == yaml.AliasNode {
		return badEvents(n, "events", "must not use aliases")
	}
	for _, child := range n.Content {
		if err := scanSubtree(child); err != nil {
			return err
		}
	}
	return nil
}

func leaf(n *yaml.Node, path string, kind leafKind, set func(leafValue)) error {
	if n.Kind != yaml.ScalarNode {
		return badEvents(n, path, "must be a single value")
	}
	switch kind {
	case leafBool:
		if n.ShortTag() == "!!bool" {
			switch n.Value {
			case "true", "True", "TRUE":
				set(leafValue{b: true})
				return nil
			case "false", "False", "FALSE":
				set(leafValue{})
				return nil
			}
		}
		return badEvents(n, path, "must be true or false")
	case leafThreshold:
		if d, ok := eventDuration(n); ok && d > 0 {
			set(leafValue{d: d})
			return nil
		}
		return badEvents(n, path, "must be a positive duration")
	case leafGap:
		if n.ShortTag() == "!!int" && n.Value == "0" {
			set(leafValue{})
			return nil
		}
		if d, ok := eventDuration(n); ok && d >= 0 {
			set(leafValue{d: d})
			return nil
		}
		return badEvents(n, path, "must be a non-negative duration")
	}
	if v, err := strconv.Atoi(n.Value); n.ShortTag() == "!!int" && err == nil && strconv.Itoa(v) == n.Value && v > 0 {
		set(leafValue{n: v})
		return nil
	}
	return badEvents(n, path, "must be a positive whole number")
}

func eventDuration(n *yaml.Node) (time.Duration, bool) {
	if n.ShortTag() != "!!str" {
		return 0, false
	}
	d, err := time.ParseDuration(n.Value)
	return d, err == nil
}

func scanRoot(raw []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return decodeFailure("decode", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	seen := map[*yaml.Node]int{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch {
		case isMergeKey(k):
			if err := scanMerged(k, v, 1, seen); err != nil {
				return err
			}
		case bindsEvents(k):
			if err := checkEventsKey(k); err != nil {
				return err
			}
		}
	}
	return nil
}

func isMergeKey(k *yaml.Node) bool {
	return k.Kind == yaml.ScalarNode && k.Value == "<<" && (k.Tag == "" || k.Tag == "!" || k.ShortTag() == "!!merge")
}

func resolveAlias(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func bindsEvents(k *yaml.Node) bool {
	t := resolveAlias(k)
	if t.Kind != yaml.ScalarNode {
		return false
	}
	if t.ShortTag() == "!!binary" {
		data, err := base64.StdEncoding.DecodeString(t.Value)
		return err == nil && string(data) == "events"
	}
	return t.Value == "events"
}

func checkEventsKey(k *yaml.Node) error {
	if k.Kind == yaml.ScalarNode && k.Anchor == "" && k.ShortTag() == "!!str" {
		return nil
	}
	return badEvents(k, "events", "must be written as a plain top-level key")
}

func scanMerged(key, val *yaml.Node, level int, seen map[*yaml.Node]int) error {
	if level > maxEventsMergeDepth {
		return badEvents(key, "events", "is checked through too many nested merge keys")
	}
	val = resolveAlias(val)
	sources := []*yaml.Node{val}
	if val.Kind == yaml.SequenceNode {
		sources = val.Content
	}
	for _, src := range sources {
		src = resolveAlias(src)
		if src.Kind != yaml.MappingNode {
			continue
		}
		if entered, ok := seen[src]; ok && level <= entered {
			continue
		}
		for i := 0; i+1 < len(src.Content); i += 2 {
			k, v := src.Content[i], src.Content[i+1]
			switch {
			case isMergeKey(k):
				if err := scanMerged(k, v, level+1, seen); err != nil {
					return err
				}
			case bindsEvents(k):
				return badEvents(k, "events", "must not come through a merge key; write it at the top level of the file")
			}
		}
		seen[src] = level
	}
	return nil
}
