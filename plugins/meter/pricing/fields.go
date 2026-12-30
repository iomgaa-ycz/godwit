package pricing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

type setter func(path string, value json.RawMessage) error

type fields map[string]setter

func (f fields) read(path string, raw json.RawMessage) error {
	return eachKey(path, raw, func(name, at string, value json.RawMessage) error {
		set, known := f[name]
		if !known {
			return fmt.Errorf("%s is not a known key", at)
		}
		return set(at, value)
	})
}

func eachKey(path string, raw json.RawMessage, visit func(name, path string, value json.RawMessage) error) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if first != json.Delim('{') {
		return fmt.Errorf("%s must be a map", path)
	}
	seen := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		name, _ := key.(string)
		at := path + "." + name
		if seen[name] {
			return fmt.Errorf("%s is written twice", at)
		}
		seen[name] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if bytes.Equal(value, []byte("null")) {
			return fmt.Errorf("%s is null; write a value or leave the key out", at)
		}
		if err := visit(name, at, value); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: trailing data", path)
	}
	return nil
}

func decoded[T any](to *T, kind string) setter {
	return func(path string, value json.RawMessage) error {
		if err := json.Unmarshal(value, to); err != nil {
			return fmt.Errorf("%s must be %s", path, kind)
		}
		return nil
	}
}

func text(to *string) setter { return decoded(to, "a string") }

func flag(to *bool) setter { return decoded(to, "true or false") }

func days(to *int) setter {
	return func(path string, value json.RawMessage) error {
		v, err := strconv.ParseInt(string(value), 10, 32)
		if err != nil || v <= 0 {
			return fmt.Errorf("%s must be a positive whole number", path)
		}
		*to = int(v)
		return nil
	}
}

func decimal(to *int64, places int, least, most int64) setter {
	return func(path string, value json.RawMessage) error {
		v, err := plainUnits(value, places, least, most)
		if err != nil {
			return fmt.Errorf("%s %w", path, err)
		}
		*to = v
		return nil
	}
}
