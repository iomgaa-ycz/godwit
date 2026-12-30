package chat

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func (kind) Continue(_ context.Context, call *contract.Call, forwarded []contract.Event) (any, contract.EventFilter, error) {
	if call == nil {
		return nil, nil, &contract.InternalError{Message: "chat: missing call for continuation"}
	}
	orig, ok := call.IR.(*ir.Request)
	if !ok || orig == nil {
		return nil, nil, &contract.InternalError{Message: "chat: continuation requires chat request IR"}
	}
	var thinking, text strings.Builder
	var before ir.Usage
	for i, ev := range forwarded {
		p, ok := ev.Payload.(ir.Event)
		if !ok {
			return nil, nil, &contract.InternalError{
				Message: fmt.Sprintf("chat: continuation history event %d has payload %T, not the chat IR event", i, ev.Payload),
			}
		}
		switch p.Kind {
		case ir.KThink:
			thinking.WriteString(p.Text)
		case ir.KText:
			text.WriteString(p.Text)
		}
		before.Add(p.Usage)
	}

	echo := strings.TrimRightFunc(text.String(), unicode.IsSpace)
	var parts []ir.Part
	if thinking.Len() > 0 {
		parts = append(parts, ir.Part{Kind: ir.Thinking, Text: thinking.String()})
	}
	if echo != "" {
		parts = append(parts, ir.Part{Kind: ir.Text, Text: echo})
	}
	next := *orig
	next.Messages = append(slices.Clone(orig.Messages), ir.Message{Role: "assistant", Parts: parts})
	next.Resume = true
	filter := &continuationFilter{echo: echo, before: before}
	return &next, filter.apply, nil
}

type continuationFilter struct {
	echo, seen string
	before     ir.Usage
}

func (f *continuationFilter) apply(ev contract.Event) ([]contract.Event, error) {
	p, ok := ev.Payload.(ir.Event)
	if !ok {
		return nil, &contract.InternalError{
			Message: fmt.Sprintf("chat: continuation event has payload %T, not the chat IR event", ev.Payload),
		}
	}
	switch p.Kind {
	case ir.KThink:
		return nil, nil
	case ir.KText:
		if p.Text = f.unecho(p.Text); p.Text == "" {
			return nil, nil
		}
	}

	p.Usage = continuationUsageSum(p.Usage, f.before, p.Kind == ir.KStart)
	ev.Payload = p
	if ev.Usage != nil {

		ev.Usage = maps.Clone(ev.Usage)
		for _, measure := range []struct {
			name  string
			value int
		}{
			{InputTokens, p.Usage.Input},
			{OutputTokens, p.Usage.Output},
			{CacheReadTokens, p.Usage.CacheRead},
			{CacheWriteTokens, p.Usage.CacheWrite},
		} {
			if q, exists := ev.Usage[measure.name]; exists {
				q.Value = float64(measure.value)
				ev.Usage[measure.name] = q
			}
		}
		if q, exists := ev.Usage[CacheWriteTokens]; exists && p.Usage.CacheWrite1h > 0 {
			q.Value = float64(p.Usage.CacheWrite1h)
			ev.Usage[CacheWrite1hTokens] = q
		}
	}
	return []contract.Event{ev}, nil
}

func continuationUsageSum(u, before ir.Usage, all bool) ir.Usage {
	add := func(current, previous int) int {
		if all || current > 0 {
			return current + previous
		}
		return current
	}
	u.Input = add(u.Input, before.Input)
	u.Output = add(u.Output, before.Output)
	u.CacheRead = add(u.CacheRead, before.CacheRead)
	u.CacheWrite = add(u.CacheWrite, before.CacheWrite)
	u.CacheWrite1h = add(u.CacheWrite1h, before.CacheWrite1h)
	return u
}

func (f *continuationFilter) unecho(s string) string {
	if f.echo == "" {
		return s
	}
	f.seen += s
	if len(f.seen) < len(f.echo) && strings.HasPrefix(f.echo, f.seen) {
		return ""
	}
	if strings.HasPrefix(f.seen, f.echo) {
		s = f.seen[len(f.echo):]
	} else {
		s = f.seen
	}
	f.seen, f.echo = "", ""
	return s
}
