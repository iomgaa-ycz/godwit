package ledger

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func fill(v reflect.Value, text string, n *int) {
	*n++
	switch v.Kind() {
	case reflect.String:
		v.SetString(text[*n*3 : *n*3+3])
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(*n%100 + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(*n%100 + 1)) //nolint:gosec
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(*n))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), text, n)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		for i := range 2 {
			fill(v.Index(i), text, n)
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		for range 2 {
			key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
			fill(key, text, n)
			fill(elem, text, n)
			v.SetMapIndex(key, elem)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i), text, n)
			}
		}
	default:
		panic("fill: unsupported kind " + v.Kind().String())
	}
}

func scribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("scribbled")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 1000)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(v.Uint() + 1000)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1000)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			scribble(v.Index(i))
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(key))
			scribble(elem)
			v.SetMapIndex(key, elem)
		}
		v.SetMapIndex(reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				scribble(v.Field(i))
			}
		}
	default:
		panic("scribble: unsupported kind " + v.Kind().String())
	}
}

func pointsInto(v reflect.Value, lo, hi uintptr) bool {
	switch v.Kind() {
	case reflect.String:
		if v.Len() == 0 {
			return false
		}
		p := uintptr(unsafe.Pointer(unsafe.StringData(v.String()))) //nolint:gosec
		return p >= lo && p < hi
	case reflect.Pointer, reflect.Interface:
		return !v.IsNil() && pointsInto(v.Elem(), lo, hi)
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if pointsInto(v.Index(i), lo, hi) {
				return true
			}
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			if pointsInto(it.Key(), lo, hi) || pointsInto(it.Value(), lo, hi) {
				return true
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if pointsInto(v.Field(i), lo, hi) {
				return true
			}
		}
	}
	return false
}

func TestDerivedEntryIsIsolatedFromTheCallersRecord(t *testing.T) {
	huge := strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789", 1<<17) + "call_endaccount_change"
	lo := uintptr(unsafe.Pointer(unsafe.StringData(huge))) //nolint:gosec
	at := time.Now().UTC().Truncate(time.Second)
	for _, kind := range []contract.RecordKind{contract.RecordCallEnd, contract.RecordAccountChange} {
		t.Run(string(kind), func(t *testing.T) {
			build := func() contract.Record {
				var r contract.Record
				fill(reflect.ValueOf(&r).Elem(), huge, new(int))
				from := strings.Index(huge, string(kind))
				r.Kind, r.At = contract.RecordKind(huge[from:from+len(kind)]), at
				r.Call.Stats.Version, r.Call.Summaries.Version = 1, 1
				return r
			}
			r, twin := build(), build()
			s := newStore(t, t.TempDir(), 2000)
			scanned(t, s)
			g := newGate(t, s)
			g.hold()
			s.ObserveRecord(t.Context(), r)
			g.awaitReached(t)
			scribble(reflect.ValueOf(&r).Elem())
			g.open()
			s.flush()
			snap := s.currentSnapshot()
			want := deriveDetached(twin, nil)
			var got, expected, aliased reflect.Value
			if kind == contract.RecordCallEnd {
				row := snap.tail[len(snap.tail)-1]
				want.place(ledgerapi.Summary{Day: row.Day, Offset: row.Offset, Segment: row.Segment, DayGeneration: row.DayGeneration}, dayState{})
				got, expected = reflect.ValueOf(row), reflect.ValueOf(*want.summary)
				aliased = got
			} else {
				event := tailRowsOf(t, snap.events.tail[len(snap.events.tail)-1:])[0]
				got, expected = reflect.ValueOf(event.Record), reflect.ValueOf(want.event.Record)
				aliased = expected
			}
			if !reflect.DeepEqual(got.Interface(), expected.Interface()) {
				t.Fatalf("the indexed entry changed after the caller mutated its record:\n got %+v\nwant %+v", got.Interface(), expected.Interface())
			}
			if pointsInto(aliased, lo, lo+uintptr(len(huge))) {
				t.Fatal("an indexed entry string still points into the caller's larger string")
			}
		})
	}
}
