package engine

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestValidateAccountSettingsUsesCurrentGuardedParser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		before := f.acct.Accounts()
		if err := f.eng.ValidateAccountSettings("absent", nil); !errors.Is(err, ErrAdapterUnavailable) {
			t.Fatal("missing adapter classification", err)
		}
		raw := json.RawMessage(`{"setting":"value"}`)
		if err := f.eng.ValidateAccountSettings("up", raw); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.ups[0].parsed[len(f.ups[0].parsed)-1], raw) {
			t.Fatal("parser did not receive settings")
		}
		f.ups[0].parsePanic = true
		if err := f.eng.ValidateAccountSettings("up", raw); err == nil {
			t.Fatal("panic not reported")
		}
		f.ups[0].parsePanic = false
		f.ups[0].parse = func(json.RawMessage) (any, error) { return nil, nil }
		if err := f.eng.ValidateAccountSettings("up", raw); err == nil {
			t.Fatal("nil parser result accepted")
		}
		if !reflect.DeepEqual(before, f.acct.Accounts()) {
			t.Fatal("validation mutated accounts")
		}
	})
}

type settingsPanicValue struct{ formatted *bool }

func (v settingsPanicValue) String() string {
	*v.formatted = true
	return "test-only-private-settings"
}

func TestValidateAccountSettingsPanicBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		before := f.acct.Accounts()
		const marker = "test-only-private-settings"
		raw := json.RawMessage(`{"private":"` + marker + `"}`)
		formatted := false
		for i, value := range []any{string(raw), errors.New(marker), settingsPanicValue{&formatted}, nil} {
			f.ups[0].parse = func(json.RawMessage) (any, error) { panic(value) }
			err := f.eng.ValidateAccountSettings("up", raw)
			var internal *contract.InternalError
			if !errors.As(err, &internal) {
				t.Fatal("plugin panic was not returned as an observable internal error")
			}
			if formatted || strings.Contains(err.Error(), marker) || strings.Contains(f.logs.String(), marker) {
				t.Fatal("untrusted panic value was formatted or exposed")
			}
			if got := f.count(hook.SlotUpstream, "up-up", hook.EventPanic); got != uint64(i+1) {
				t.Fatal("plugin panic was not counted exactly once")
			}
		}
		if !strings.Contains(f.logs.String(), `"msg":"plugin panicked"`) || !strings.Contains(f.logs.String(), `"stack":`) {
			t.Fatal("safe plugin panic diagnostic missing")
		}
		if !reflect.DeepEqual(before, f.acct.Accounts()) {
			t.Fatal("failed validation mutated accounts")
		}
	})
}
