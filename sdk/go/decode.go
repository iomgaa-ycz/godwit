package godwit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

type parser interface {
	parse(raw json.RawMessage) error
}

type checker interface {
	check() error
}

type content interface {
	content() reflect.Value
}

var rawType = reflect.TypeFor[json.RawMessage]()

func decodeBody(body []byte, target any) error {
	if !utf8.Valid(body) {
		return errors.New("the answer is not valid UTF-8")
	}
	return decode(body, reflect.ValueOf(target).Elem())
}

func decode(raw json.RawMessage, target reflect.Value) error {
	if own, ok := target.Addr().Interface().(parser); ok {
		return own.parse(raw)
	}
	if target.Type() == rawType {
		target.SetBytes(bytes.Clone(raw))
		return nil
	}
	null := isNull(raw)
	switch target.Kind() {
	case reflect.Interface:
		return unmarshal(raw, target)
	case reflect.Pointer:
		if null {
			return nil
		}
		target.Set(reflect.New(target.Type().Elem()))
		return decode(raw, target.Elem())
	}
	if null {
		return errors.New("unexpected null")
	}
	switch target.Kind() {
	case reflect.Struct:
		return decodeStruct(raw, target)
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return errors.New("expected a list")
		}
		target.Set(reflect.MakeSlice(target.Type(), len(items), len(items)))
		for index, item := range items {
			if err := decode(item, target.Index(index)); err != nil {
				return fmt.Errorf("[%d]: %w", index, err)
			}
		}
		return nil
	case reflect.Map:
		var items map[string]json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return errors.New("expected an object")
		}
		target.Set(reflect.MakeMapWithSize(target.Type(), len(items)))
		for key, item := range items {
			value := reflect.New(target.Type().Elem()).Elem()
			if err := decode(item, value); err != nil {
				return fmt.Errorf("{}: %w", err)
			}
			target.SetMapIndex(reflect.ValueOf(key), value)
		}
		return nil
	case reflect.Int64:
		return decodeInteger(raw, target)
	}
	return unmarshal(raw, target)
}

func decodeStruct(raw json.RawMessage, target reflect.Value) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return errors.New("expected an object")
	}
	for index := range target.NumField() {
		field, value := target.Type().Field(index), target.Field(index)
		name, optional := jsonName(field)
		if name == "-" {
			if field.Type == rawType {
				value.SetBytes(bytes.Clone(raw))
			}
			continue
		}
		item, present := fields[name]
		container := field.Type.Kind() == reflect.Slice || field.Type.Kind() == reflect.Map
		nullable := container && optional || field.Tag.Get("nullable") == "true"
		switch {
		case !present && optional, present && nullable && isNull(item):
			continue
		case !present:
			return fmt.Errorf(".%s: missing", name)
		}
		if err := decode(item, value); err != nil {
			return fmt.Errorf(".%s: %w", name, err)
		}
	}
	if own, ok := target.Addr().Interface().(checker); ok {
		return own.check()
	}
	return nil
}

func decodeInteger(raw json.RawMessage, target reflect.Value) error {
	if whole, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		target.SetInt(whole)
		return nil
	}
	var number float64
	if json.Unmarshal(raw, &number) != nil || number != math.Trunc(number) || math.Abs(number) >= math.MaxInt64 {
		return errors.New("expected an integer")
	}
	target.SetInt(int64(number))
	return nil
}

func unmarshal(raw json.RawMessage, target reflect.Value) error {
	if json.Unmarshal(raw, target.Addr().Interface()) != nil {
		return fmt.Errorf("expected a %s", target.Kind())
	}
	return nil
}

func isNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func jsonName(field reflect.StructField) (string, bool) {
	name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name, options == "omitzero"
}

func encodeBody(body any) ([]byte, error) {
	encoded, err := encodeJSON(body)
	switch {
	case errors.Is(err, errNilValue):
		return nil, errNilValue
	case err != nil:
		return nil, argumentError("the request cannot be written as JSON")
	}
	if !validText(reflect.ValueOf(body)) {
		return nil, argumentError("the request holds text that is not valid UTF-8")
	}
	return encoded, nil
}

func validText(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.String:
		return utf8.ValidString(value.String())
	case reflect.Interface, reflect.Pointer:
		return value.IsNil() || validText(value.Elem())
	case reflect.Map:
		for entries := value.MapRange(); entries.Next(); {
			if !validText(entries.Key()) || !validText(entries.Value()) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		if value.Type() == rawType {
			return utf8.Valid(value.Bytes())
		}
		if value.Type().Elem().Kind() == reflect.Uint8 {
			return true
		}
		for index := range value.Len() {
			if !validText(value.Index(index)) {
				return false
			}
		}
	case reflect.Struct:
		if own, ok := value.Interface().(content); ok {
			return validText(own.content())
		}
		for index := range value.NumField() {
			field := value.Type().Field(index)
			if field.IsExported() && field.Tag.Get("json") != "-" && !validText(value.Field(index)) {
				return false
			}
		}
	}
	return true
}
