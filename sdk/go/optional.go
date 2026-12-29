package godwit

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

var errNilValue = errors.New("godwit: a field is set to nil; use Null to send null, or leave the field out")

// Optional is a field of a partial update that has three states. The zero value
// leaves the field out, so the gateway keeps the setting. [Null] sends null, which
// removes the setting. [Set] sends a value.
type Optional[T any] struct {
	state state
	value T
}

type state int

const (
	stateAbsent state = iota
	stateNull
	stateSet
)

// Set returns a field that sends value. A nil value is refused before anything is
// sent, because it would remove the setting: use [Null] for that.
func Set[T any](value T) Optional[T] {
	return Optional[T]{state: stateSet, value: value}
}

// Null returns a field that sends null, which removes the setting.
func Null[T any]() Optional[T] {
	return Optional[T]{state: stateNull}
}

// IsZero reports whether the field is left out.
func (o Optional[T]) IsZero() bool {
	return o.state == stateAbsent
}

// MarshalJSON writes the value, or null for a field without one.
func (o Optional[T]) MarshalJSON() ([]byte, error) {
	if o.state != stateSet {
		return []byte("null"), nil
	}
	encoded, err := encodeJSON(o.value)
	if err == nil && isNull(encoded) {
		return nil, errNilValue
	}
	return encoded, err
}

// UnmarshalJSON reads null as [Null] and everything else as [Set].
func (o *Optional[T]) UnmarshalJSON(raw []byte) error {
	if isNull(raw) {
		*o = Null[T]()
		return nil
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("decode an optional field: %w", err)
	}
	*o = Set(value)
	return nil
}

func (o Optional[T]) content() reflect.Value {
	return reflect.ValueOf(&o.value).Elem()
}
