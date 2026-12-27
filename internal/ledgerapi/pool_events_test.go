package ledgerapi

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPoolEventAnswerTypesCarryOnlyPlainFacts(t *testing.T) {
	banned := []string{"err", "request", "credential", "proxy", "setting", "secret", "token", "message", "raw"}
	seen := map[reflect.Type]bool{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(path, typ.Elem())
		case reflect.Map:
			walk(path, typ.Key())
			walk(path, typ.Elem())
		case reflect.Struct:
			if typ == reflect.TypeFor[time.Time]() {
				return
			}
			for i := range typ.NumField() {
				f := typ.Field(i)
				for _, word := range banned {
					if strings.Contains(strings.ToLower(f.Name), word) {
						t.Errorf("%s.%s names a forbidden concept", path, f.Name)
					}
				}
				walk(path+"."+f.Name, f.Type)
			}
		case reflect.String, reflect.Int, reflect.Bool:
		default:
			t.Errorf("%s has kind %s", path, typ.Kind())
		}
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[PoolEvent](), reflect.TypeFor[EventImpact](), reflect.TypeFor[CallEvents](), reflect.TypeFor[EventQuery]()} {
		walk(typ.Name(), typ)
	}
}

func TestRequestStaysComparableAndKindsAreFixed(t *testing.T) {
	if !reflect.TypeFor[Request]().Comparable() {
		t.Fatal("Request must stay comparable")
	}
	if got := PoolEventKinds(); len(got) != 5 || got[0] != PoolEventQuota || got[4] != PoolEventSlow {
		t.Fatalf("kinds %v", got)
	}
}
