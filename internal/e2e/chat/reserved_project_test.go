package chat_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
)

const (
	reservedKnownKey   = "fake-test-caller"
	reservedUnknownKey = "fake-other-caller"
	reservedAuthConfig = `{"keys":[{"id":"test-identity","key":"` + reservedKnownKey + `","projects":["allowed"]}]}`
)

func callEnds(w *world) []contract.Record {
	var ends []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordCallEnd {
			ends = append(ends, rec)
		}
	}
	return ends
}

func reservedHeaders(key, project string) map[string]string {
	h := map[string]string{"Authorization": "Bearer " + key}
	if project != "" {
		h[contract.HeaderProject] = project
	}
	return h
}

func TestReservedProjectCallEnd(t *testing.T) {
	for _, tc := range []struct {
		name         string
		key, project string
		status       int
		declared     string
		keyID        string
		upstream     int
	}{
		{"none", reservedKnownKey, "none", 403, "", "test-identity", 0},
		{"tilde", reservedKnownKey, "~x", 403, "~x", "test-identity", 0},
		{"denied", reservedKnownKey, "denied", 403, "denied", "test-identity", 0},
		{"absent", reservedKnownKey, "", 200, "", "test-identity", 1},
		{"unknown none", reservedUnknownKey, "none", 401, "", "", 0},
		{"unknown denied", reservedUnknownKey, "denied", 401, "", "", 0},
		{"unknown absent", reservedUnknownKey, "", 401, "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := okUpstream(t)
			w := worldOn(t, u, options{authCfg: reservedAuthConfig})
			r := w.callHeaders(request(false, ""), reservedHeaders(tc.key, tc.project))
			if r.status != tc.status || u.count() != tc.upstream {
				t.Fatalf("status %d with %d upstream requests, want %d and %d", r.status, u.count(), tc.status, tc.upstream)
			}
			invalid := w.count(hook.SlotAuth, statickeys.ID, "invalid_record_field")
			logs := w.logs.String()
			ends := callEnds(w)
			if len(ends) != 1 {
				t.Fatalf("%d call end records, want 1", len(ends))
			}
			call := ends[0].Call
			if call.DeclaredProject != tc.declared || call.KeyID != tc.keyID || call.Project != "" {
				t.Errorf("declared %q key %q project %q, want %q, %q and none", call.DeclaredProject, call.KeyID, call.Project, tc.declared, tc.keyID)
			}
			if tc.status == 403 && call.Code != "project_not_allowed" {
				t.Errorf("code %q, want project_not_allowed", call.Code)
			}
			if invalid != 0 {
				t.Errorf("invalid_record_field counted %d times", invalid)
			}
			for _, shown := range []string{"~x", "denied", reservedKnownKey, reservedUnknownKey} {
				if strings.Contains(logs, shown) || strings.Contains(string(r.body), shown) {
					t.Errorf("the logs or the reply hold %q", shown)
				}
			}
		})
	}
}

type secondAuth struct {
	mu      sync.Mutex
	asked   int
	verdict contract.AuthVerdict
}

func (s *secondAuth) Authenticate(context.Context, *contract.Envelope) (contract.AuthVerdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	return s.verdict, nil
}

func (s *secondAuth) askedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

func secondAuthManifest(s *secondAuth) contract.Manifest {
	return contract.Manifest{ID: "second-auth", Slots: []string{"auth"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().Auth("second-auth", s)
		return err //nolint:wrapcheck
	}}
}

func TestReservedProjectWithSeveralAuthPlugins(t *testing.T) {
	refuse := func(declared string) contract.AuthVerdict {
		return contract.AuthVerdict{
			Reject:          &contract.Reject{Status: http.StatusForbidden, Type: "permission_error", Code: "second_refused", Message: "refused by the second plugin"},
			DeclaredProject: declared, KeyID: "second-id",
		}
	}
	allow := contract.AuthVerdict{Caller: &contract.Caller{KeyID: "second-id"}}
	for _, tc := range []struct {
		name         string
		key, project string
		second       contract.AuthVerdict
		status       int
		asked        int
		upstream     int
		declared     string
		keyID        string
	}{
		{"known-none", reservedKnownKey, "none", allow, 403, 0, 0, "", "test-identity"},
		{"known-denied", reservedKnownKey, "denied", allow, 403, 0, 0, "denied", "test-identity"},
		{"known-absent", reservedKnownKey, "", refuse("p2-declared"), 200, 0, 1, "", "test-identity"},
		{"unknown-none-allow", reservedUnknownKey, "none", allow, 200, 1, 1, "", "second-id"},
		{"unknown-denied-reject", reservedUnknownKey, "denied", refuse("p2-declared"), 403, 1, 0, "p2-declared", "second-id"},
		{"unknown-absent-reject", reservedUnknownKey, "", refuse(""), 403, 1, 0, "", "second-id"},
		{"unknown-none-reject-empty", reservedUnknownKey, "none", refuse(""), 403, 1, 0, "", "second-id"},
		{"unknown-none-noncompliant", reservedUnknownKey, "none", refuse("none"), 403, 1, 0, "none", "second-id"},
		{"unknown-none-nothing", reservedUnknownKey, "none", contract.AuthVerdict{}, 401, 1, 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := &secondAuth{verdict: tc.second}
			u := okUpstream(t)
			w := worldOn(t, u, options{authCfg: reservedAuthConfig, extra: []contract.Manifest{secondAuthManifest(second)}})
			r := w.callHeaders(request(false, ""), reservedHeaders(tc.key, tc.project))
			if r.status != tc.status || u.count() != tc.upstream {
				t.Fatalf("status %d with %d upstream requests, want %d and %d", r.status, u.count(), tc.status, tc.upstream)
			}
			asked := second.askedCount()
			ends := callEnds(w)
			if asked != tc.asked {
				t.Errorf("the second plugin was asked %d times, want %d", asked, tc.asked)
			}
			if len(ends) != 1 {
				t.Fatalf("%d call end records, want 1", len(ends))
			}
			if call := ends[0].Call; call.DeclaredProject != tc.declared || call.KeyID != tc.keyID {
				t.Errorf("declared %q key %q, want %q and %q", call.DeclaredProject, call.KeyID, tc.declared, tc.keyID)
			}
		})
	}
}

func TestReservedProjectConfigRefusesToStart(t *testing.T) {
	for _, projects := range []string{`["none"]`, `["~x"]`} {
		t.Run(projects, func(t *testing.T) {
			w := &world{t: t, logs: &logBuf{}, m: &meter{}, obs: &observer{}}
			err := w.plugins(options{
				authCfg:  `{"keys":[{"id":"test-identity","key":"` + reservedKnownKey + `","projects":` + projects + `}]}`,
				wantFail: []string{statickeys.ID},
			})
			defer func() {
				if err := w.rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			if err == nil || !strings.Contains(err.Error(), "no auth plugin") {
				t.Fatalf("engine.New: %v; want it to refuse with no auth plugin", err)
			}
		})
	}
}
