package hook_test

import (
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestAuthRecordMetadataUsesDecidingPlugin(t *testing.T) {
	first := &fakeAuth{v: contract.AuthVerdict{DeclaredProject: "ignored", KeyID: "ignored-id"}}
	second := &fakeAuth{v: contract.AuthVerdict{Reject: &contract.Reject{Status: 403}, DeclaredProject: "denied-project", KeyID: "known-id"}}
	third := &fakeAuth{v: contract.AuthVerdict{Reject: &contract.Reject{}, DeclaredProject: "late", KeyID: "late-id"}}
	g, log := newGuard()
	caller, v := g.Authenticate(newScope(t), auths(first, second, third), &contract.Envelope{})
	if caller != nil || v.Kind != hook.VerdictRefused || v.AuthPlugin != "b" || v.DeclaredProject != "denied-project" || v.KeyID != "known-id" || third.asked != 0 {
		t.Fatalf("verdict %+v", v)
	}
	if cnt(g, hook.SlotAuth, "a", "invalid_record_field") != 2 {
		t.Fatal("invalid usage not counted")
	}
	for _, value := range []string{"ignored-id", "denied-project", "known-id"} {
		if strings.Contains(log.String(), value) {
			t.Fatalf("metadata logged: %q", value)
		}
	}
}

func TestAuthRecordMetadataValidation(t *testing.T) {
	for _, mode := range []string{"accepted", "caller misuse", "reject long", "reject invalid", "reject boundary", "both"} {
		t.Run(mode, func(t *testing.T) {
			verdict := contract.AuthVerdict{Reject: &contract.Reject{}, DeclaredProject: "project", KeyID: "key-id"}
			switch mode {
			case "accepted":
				verdict = contract.AuthVerdict{Caller: &contract.Caller{KeyID: strings.Repeat("界", 513)}}
			case "caller misuse":
				verdict.Caller = &contract.Caller{KeyID: "caller"}
				verdict.Reject = nil
			case "reject long":
				verdict.DeclaredProject = strings.Repeat("界", 513)
			case "reject invalid":
				verdict.DeclaredProject = "a\xffb"
				verdict.KeyID = "c\xffd"
			case "reject boundary":
				verdict.DeclaredProject = strings.Repeat("界", 512)
			case "both":
				verdict.Caller = &contract.Caller{}
			}
			a := &fakeAuth{v: verdict}
			g, log := newGuard()
			caller, v := g.Authenticate(newScope(t), auths(a), &contract.Envelope{})
			switch mode {
			case "accepted":
				if caller == nil || v.Kind != hook.VerdictOK || v.KeyID != "" || cnt(g, hook.SlotAuth, "a", "invalid_record_field") != 1 {
					t.Fatalf("accepted %+v", v)
				}
			case "caller misuse":
				if caller == nil || v.DeclaredProject != "" || v.KeyID != "caller" || cnt(g, hook.SlotAuth, "a", "invalid_record_field") != 2 {
					t.Fatalf("misuse %+v", v)
				}
			case "reject long":
				if v.Kind != hook.VerdictRefused || v.DeclaredProject != "" || v.KeyID != "key-id" || cnt(g, hook.SlotAuth, "a", "invalid_record_field") != 1 {
					t.Fatalf("long %+v", v)
				}
			case "reject invalid":
				if v.DeclaredProject != "a�b" || v.KeyID != "c�d" {
					t.Fatalf("invalid %+v", v)
				}
			case "reject boundary":
				if v.DeclaredProject != verdict.DeclaredProject || cnt(g, hook.SlotAuth, "a", "invalid_record_field") != 0 {
					t.Fatalf("boundary %+v", v)
				}
			case "both":
				if v.Kind != hook.VerdictInternal || caller != nil {
					t.Fatalf("both %+v", v)
				}
			}
			if strings.Contains(log.String(), strings.Repeat("界", 10)) {
				t.Fatal("oversize field logged")
			}
		})
	}
}
