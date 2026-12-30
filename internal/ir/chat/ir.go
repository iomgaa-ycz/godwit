package chat

import (
	"encoding/json"
	"net/http"
	"strings"
)

type Kind string

const (
	Text       Kind = "text"
	Image      Kind = "image"
	File       Kind = "file"
	ToolCall   Kind = "tool_call"
	ToolResult Kind = "tool_result"
	Thinking   Kind = "thinking"

	Refusal Kind = "refusal"
)

type ArgsForm uint8

const (
	ArgsAbsent ArgsForm = iota

	ArgsString

	ArgsNull
)

type Part struct {
	Kind Kind

	Text string

	MediaType string
	Data      string
	URL       string

	ID string

	ToolType string
	Name     string

	Args     json.RawMessage
	ArgsForm ArgsForm

	CallID string
	Images []Part
}

type Message struct {
	Role  string
	Parts []Part
}

type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
	Strict      bool
}

type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []Tool

	ToolChoice string

	MaxTokens int
	Temp      *float64
	TopP      *float64
	Stop      []string
	Stream    bool

	Resume bool

	IncludeUsage bool

	Effort   string
	Parallel *bool

	Tier string

	CacheKey string

	Format json.RawMessage

	Extra map[string]json.RawMessage

	Header http.Header
}

type EventKind int

const (
	KStart EventKind = iota
	KText
	KThink
	KToolStart
	KToolArgs
	KStop
	KUsage
	KRefusal
	KPass
)

type Event struct {
	Kind EventKind
	Text string
	ID   string
	Name string

	ToolType string

	ArgsForm ArgsForm
	MsgID    string
	Model    string

	Stop string

	FinishRaw string

	Usage Usage

	OtherText bool
}

type Usage struct {
	Input        int
	Output       int
	CacheRead    int
	CacheWrite   int
	CacheWrite1h int
}

func (u *Usage) Add(v Usage) {
	if v.Input > 0 {
		u.Input = v.Input
	}
	if v.Output > 0 {
		u.Output = v.Output
	}
	if v.CacheRead > 0 {
		u.CacheRead = v.CacheRead
	}
	if v.CacheWrite > 0 {
		u.CacheWrite = v.CacheWrite
	}
	if v.CacheWrite1h > 0 {
		u.CacheWrite1h = v.CacheWrite1h
	}
	u.CacheWrite1h = min(u.CacheWrite1h, u.CacheWrite)
}

type Result struct {
	ID    string
	Model string
	Parts []Part

	Stop string

	FinishRaw string
	Usage     Usage

	OtherText bool
}

type Collector struct {
	res  Result
	args strings.Builder

	form ArgsForm

	text   strings.Builder
	textAt int
}

func (c *Collector) last(k Kind) *Part {
	if n := len(c.res.Parts); n > 0 && c.res.Parts[n-1].Kind == k {
		return &c.res.Parts[n-1]
	}
	return nil
}

func (c *Collector) grow(i int, s string) {
	if c.textAt != i+1 {
		c.flush()
		c.text.WriteString(c.res.Parts[i].Text)
		c.textAt = i + 1
	}
	c.text.WriteString(s)
}

func (c *Collector) flush() {
	if c.textAt > 0 {
		c.res.Parts[c.textAt-1].Text = c.text.String()
		c.text = strings.Builder{}
		c.textAt = 0
	}
}

func (c *Collector) appendText(k Kind, s string) {
	if p := c.last(k); p != nil {
		c.grow(len(c.res.Parts)-1, s)
		return
	}
	c.closeTool()
	c.res.Parts = append(c.res.Parts, Part{Kind: k, Text: s})
}

func (c *Collector) takeForm(f ArgsForm) {
	switch {
	case f == ArgsString:
		c.form = ArgsString
	case f == ArgsNull && c.form == ArgsAbsent:
		c.form = ArgsNull
	}
}

func (c *Collector) closeTool() {
	if p := c.last(ToolCall); p != nil && p.Args == nil {
		s := strings.TrimSpace(c.args.String())
		if s == "" {
			s = "{}"
		}
		p.Args = json.RawMessage(s)
		p.ArgsForm = c.form
		c.args.Reset()
		c.form = ArgsAbsent
	}
}

func (c *Collector) Add(ev Event) {
	c.res.Usage.Add(ev.Usage)
	c.res.OtherText = c.res.OtherText || ev.OtherText
	switch ev.Kind {
	case KStart:
		c.res.ID, c.res.Model = ev.MsgID, ev.Model
	case KText:
		c.appendText(Text, ev.Text)
	case KThink:
		c.appendText(Thinking, ev.Text)
	case KRefusal:
		c.appendText(Refusal, ev.Text)
	case KToolStart:
		c.closeTool()
		c.res.Parts = append(c.res.Parts, Part{Kind: ToolCall, ID: ev.ID, Name: ev.Name, ToolType: ev.ToolType})
		c.takeForm(ev.ArgsForm)
		c.args.WriteString(ev.Text)
	case KToolArgs:

		if p := c.last(ToolCall); p != nil && p.Args == nil && p.ToolType == "" {
			p.ToolType = ev.ToolType
		}
		c.takeForm(ev.ArgsForm)
		c.args.WriteString(ev.Text)
	case KStop:
		c.closeTool()
		c.res.Stop, c.res.FinishRaw = ev.Stop, ev.FinishRaw
	case KUsage:

	}
}

func (c *Collector) Finish() Result {
	c.flush()
	c.closeTool()

	if c.res.Stop == "" || c.res.Stop == "stop" {
		c.res.Stop = "stop"
		for _, p := range c.res.Parts {
			if p.Kind == ToolCall {
				c.res.Stop = "tool"
			}
		}
	}
	return c.res
}
