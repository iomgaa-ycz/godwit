package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	decimalInt = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

	jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

func nodeJSON(n *yaml.Node) (json.RawMessage, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	if err := writeNode(&buf, n, "config", map[*yaml.Node]bool{}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func nodeError(n *yaml.Node, path, reason string) error {
	return fmt.Errorf("%s (line %d): %s", path, n.Line, reason)
}

func writeNode(buf *bytes.Buffer, n *yaml.Node, path string, open map[*yaml.Node]bool) error {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		if open[n] {
			return nodeError(n, path, "an alias that contains itself; an anchor cannot hold an alias of its own node")
		}
		open[n] = true
		defer delete(open, n)
	}
	switch tag := n.ShortTag(); n.Kind {
	case yaml.MappingNode:
		if tag != "!!map" {
			return nodeError(n, path, "the tag "+tag+" is not supported")
		}
		return writeMapping(buf, n, path, open)
	case yaml.SequenceNode:
		if tag != "!!seq" {
			return nodeError(n, path, "the tag "+tag+" is not supported")
		}
		buf.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeNode(buf, item, fmt.Sprintf("%s[%d]", path, i), open); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	default:
		return writeScalar(buf, n, path)
	}
}

func writeMapping(buf *bytes.Buffer, n *yaml.Node, path string, open map[*yaml.Node]bool) error {
	buf.WriteByte('{')
	seen := make(map[string]int, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if tag := key.ShortTag(); key.Kind != yaml.ScalarNode || tag != "!!str" {
			if tag == "!!merge" {
				return nodeError(key, path, "a merge key (<<) is not supported; it pulls in keys written elsewhere")
			}
			return nodeError(key, path, "a map key must be a string, this one is tagged "+tag)
		}

		keyPath := path + "." + key.Value
		if first, dup := seen[key.Value]; dup {
			return nodeError(key, keyPath, fmt.Sprintf("the key is repeated; it was first given on line %d", first))
		}
		seen[key.Value] = key.Line
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := writeString(buf, key.Value); err != nil {
			return err
		}
		buf.WriteByte(':')
		if err := writeNode(buf, val, keyPath, open); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

func writeScalar(buf *bytes.Buffer, n *yaml.Node, path string) error {
	switch tag := n.ShortTag(); tag {
	case "!!str":
		return writeString(buf, n.Value)
	case "!!bool":

		switch n.Value {
		case "true", "True", "TRUE":
			buf.WriteString("true")
		case "false", "False", "FALSE":
			buf.WriteString("false")
		default:
			return nodeError(n, path, "a !!bool tag on a value that is neither true nor false")
		}
	case "!!null":

		switch n.Value {
		case "", "~", "null", "Null", "NULL":
			buf.WriteString("null")
		default:
			return nodeError(n, path, "a !!null tag on a value that is not null")
		}
	case "!!int":

		if !decimalInt.MatchString(n.Value) {
			return nodeError(n, path, "an integer must be decimal, with no leading zero, plus sign, underscore or 0x/0o/0b prefix; quote it to make it a string")
		}
		_, intErr := strconv.ParseInt(n.Value, 10, 64)
		_, uintErr := strconv.ParseUint(n.Value, 10, 64)
		if intErr != nil && uintErr != nil {
			return nodeError(n, path, "an integer outside int64 and uint64; quote it to make it a string")
		}
		buf.WriteString(n.Value)
	case "!!float":

		if !strings.ContainsAny(n.Value, ".eE") {
			return nodeError(n, path, "an integer outside int64 and uint64 (or an integer under a !!float tag); quote it to make it a string")
		}

		if _, err := strconv.ParseFloat(n.Value, 64); err != nil || !jsonNumber.MatchString(n.Value) {
			return nodeError(n, path, "a number JSON cannot write or float64 cannot hold (.5, 1., +1.5, .inf, .nan, !!float 1e999); quote it to make it a string")
		}
		buf.WriteString(n.Value)
	case "!!timestamp":
		return nodeError(n, path, "an unquoted date or time, which YAML reads as a timestamp and JSON cannot say; put it in quotes to keep it a string")
	default:
		return nodeError(n, path, "the tag "+tag+" is not supported; JSON has strings, numbers, booleans, null, maps and lists")
	}
	return nil
}

func writeString(buf *bytes.Buffer, s string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("write a string: %w", err)
	}
	buf.Write(b)
	return nil
}
