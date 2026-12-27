package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type message struct {
	msg    map[string]any
	blocks []map[string]any
	bufs   map[part]*strings.Builder
	done   bool
}

type part struct {
	index int
	key   string
}

func decodeObject(raw []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode Messages object: %w", err)
	}
	if m == nil {
		return nil, errors.New("decode Messages object: not an object")
	}
	return m, nil
}

func (m *message) add(frame []byte) error {
	f, err := decodeObject(frame)
	if err != nil {
		return err
	}
	typ, _ := f["type"].(string)
	if m.msg == nil {
		if typ == "ping" {
			return nil
		}
		if typ != "message_start" {
			return fmt.Errorf("%q before message_start", typ)
		}
		msg, ok := f["message"].(map[string]any)
		if !ok {
			return errors.New("message_start without a message")
		}
		m.msg = msg
		if content, ok := msg["content"].([]any); ok {
			for _, c := range content {
				if b, ok := c.(map[string]any); ok {
					m.blocks = append(m.blocks, b)
				}
			}
		}
		return nil
	}
	index := -1
	if n, ok := f["index"].(json.Number); ok {
		i, err := n.Int64()
		if err != nil {
			return fmt.Errorf("content block index: %w", err)
		}
		index = int(i)
	}
	switch typ {
	case "content_block_start":
		b, ok := f["content_block"].(map[string]any)
		if !ok || index != len(m.blocks) {
			return fmt.Errorf("content_block_start at index %d with %d blocks", index, len(m.blocks))
		}
		m.blocks = append(m.blocks, b)
	case "content_block_delta":
		if index < 0 || index >= len(m.blocks) {
			return fmt.Errorf("content_block_delta for unknown index %d", index)
		}
		m.delta(m.blocks[index], index, f)
	case "content_block_stop":
		if index < 0 || index >= len(m.blocks) {
			return fmt.Errorf("content_block_stop for unknown index %d", index)
		}
		return m.input(index)
	case "message_delta":
		for k, v := range f {
			if v != nil && !fixedKey(k) {
				m.msg[k] = v
			}
		}
		if d, ok := f["delta"].(map[string]any); ok {
			for k, v := range d {
				if v != nil || k != "container" {
					m.msg[k] = v
				}
			}
		}
		if u, ok := f["usage"].(map[string]any); ok {
			use, _ := m.msg["usage"].(map[string]any)
			if use == nil {
				use = map[string]any{}
			}
			for k, v := range u {
				if v != nil {
					use[k] = v
				}
			}
			m.msg["usage"] = use
		}
	case "message_stop":
		for i := range m.blocks {
			if err := m.input(i); err != nil {
				return err
			}
		}
		m.done = true
	}
	return nil
}

func (m *message) input(index int) error {
	p := part{index, "input"}
	buf := m.bufs[p]
	delete(m.bufs, p)
	if buf == nil || buf.Len() == 0 {
		return nil
	}
	var input json.RawMessage
	if err := json.Unmarshal([]byte(buf.String()), &input); err != nil {
		return fmt.Errorf("tool input of block %d: %w", index, err)
	}
	m.blocks[index]["input"] = input
	return nil
}

func fixedKey(k string) bool {
	switch k {
	case "type", "delta", "usage", "id", "role", "model", "content":
		return true
	}
	return false
}

func (m *message) delta(b map[string]any, index int, f map[string]any) {
	d, _ := f["delta"].(map[string]any)
	switch d["type"] {
	case "text_delta":
		if b["type"] == "text" {
			t, _ := d["text"].(string)
			_, _ = m.buf(b, index, "text").WriteString(t)
		}
	case "thinking_delta":
		if b["type"] == "thinking" {
			t, _ := d["thinking"].(string)
			_, _ = m.buf(b, index, "thinking").WriteString(t)
		}
	case "signature_delta":
		if b["type"] == "thinking" {
			b["signature"] = d["signature"]
		}
	case "citations_delta":
		if b["type"] == "text" {
			cs, _ := b["citations"].([]any)
			b["citations"] = append(cs, d["citation"])
		}
	case "input_json_delta":
		s, _ := d["partial_json"].(string)
		_, _ = m.buf(b, index, "input").WriteString(s)
	}
}

func (m *message) buf(b map[string]any, index int, key string) *strings.Builder {
	p := part{index, key}
	if m.bufs[p] == nil {
		if m.bufs == nil {
			m.bufs = map[part]*strings.Builder{}
		}
		m.bufs[p] = &strings.Builder{}
		if s, ok := b[key].(string); ok {
			_, _ = m.bufs[p].WriteString(s)
		}
	}
	return m.bufs[p]
}

func (m *message) bytes() ([]byte, error) {
	if m.msg == nil || !m.done {
		return nil, errors.New("the stream ended before message_stop")
	}
	for p, buf := range m.bufs {
		if p.key != "input" {
			m.blocks[p.index][p.key] = buf.String()
		}
	}
	content := make([]any, len(m.blocks))
	for i, b := range m.blocks {
		content[i] = b
	}
	m.msg["content"] = content
	out, err := json.Marshal(m.msg)
	if err != nil {
		return nil, fmt.Errorf("encode the assembled message: %w", err)
	}
	return out, nil
}
