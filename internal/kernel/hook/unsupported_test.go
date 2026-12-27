package hook_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestReadUnsupported(t *testing.T) {
	u := &contract.Unsupported{Feature: "feature-a"}
	var nilUnsupported *contract.Unsupported
	for _, tc := range []struct {
		name   string
		method hook.Method
		err    error
		want   hook.VerdictKind
	}{
		{"request", hook.TranslateRequest, u, hook.VerdictUnsupported},
		{"wrapped request", hook.TranslateRequest, fmt.Errorf("translate: %w", u), hook.VerdictUnsupported},
		{"nil", hook.TranslateRequest, nilUnsupported, hook.VerdictInternal},
		{"internal wins", hook.TranslateRequest, &contract.InternalError{Err: u}, hook.VerdictInternal},
		{"response", hook.TranslateResponse, u, hook.VerdictInternal},
		{"send", hook.UpstreamSend, u, hook.VerdictInternal},
		{"kind", hook.KindComplete, u, hook.VerdictInternal},
		{"fail open", hook.RewriteTry, u, hook.VerdictFailOpen},
		{"degrade", hook.CacheLookup, u, hook.VerdictDegraded},
		{"closing", hook.StreamClose, u, hook.VerdictDegraded},
		{"ordinary request error", hook.TranslateRequest, errors.New("bad translation"), hook.VerdictFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newGuard()
			v := g.Read(hook.Site{Method: tc.method, PluginID: "tr"}, hook.Stop{}, tc.err)
			if v.Kind != tc.want {
				t.Fatalf("verdict=%v want=%v", v.Kind, tc.want)
			}
			if tc.want == hook.VerdictUnsupported {
				if v.Unsupported != u || v.Failure != nil || len(g.Counts()) != 0 {
					t.Fatalf("unsupported=%v failure=%v counts=%v", v.Unsupported, v.Failure, g.Counts())
				}
			} else if v.Unsupported != nil {
				t.Fatal("non-request verdict carried Unsupported")
			}
			if tc.want == hook.VerdictFailure && (v.Failure.Category != contract.SourceDead || !v.CoolModelOnly) {
				t.Fatal("ordinary translation failure changed")
			}
		})
	}
}
