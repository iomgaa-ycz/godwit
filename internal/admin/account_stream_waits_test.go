package admin

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
)

var invalidStreamWaitValues = []string{
	`0`, `-1`, `3601`, `1.5`, `1.0`, `1e2`, `"60"`, `true`, `{}`, `[]`,
	`99999999999999999999`, `9223372036854775808`,
}

func createStreamWaitBody(fields string) string {
	return `{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-credential",` + fields + `}}`
}

func updateStreamWaitBody(fields string) string {
	return `{"account":"a","patch":{` + fields + `}}`
}

func writtenAccount(t *testing.T, f *writeFixture) (map[string]any, []byte) {
	t.Helper()
	raw, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc, raw
}

func wantInvalidAccount(t *testing.T, h *Handler, key, action, body, message string, f *writeFixture) {
	t.Helper()
	w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, body, nil)
	wantCode(t, w, 400, "invalid_account")
	var wire struct{ Error struct{ Message string } }
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || wire.Error.Message != message {
		t.Fatalf("%s: message %q, want %q", body, wire.Error.Message, message)
	}
	if f.calls != 0 {
		t.Fatalf("%s: an invalid file reached the watcher", body)
	}
}

func TestStreamWaitWritesRejectEachInvalidValueWithAFieldMessage(t *testing.T) {
	for _, field := range []string{"first_event_wait", "event_gap_wait"} {
		for _, raw := range invalidStreamWaitValues {
			fields := `"` + field + `":` + raw
			t.Run("create/"+field+"/"+raw, func(t *testing.T) {
				h, key, f := accountWriteFixture(t, "create", "success")
				wantInvalidAccount(t, h, key, "create", createStreamWaitBody(fields), field+": invalid", f)
				if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("an invalid definition was written")
				}
			})
			t.Run("update/"+field+"/"+raw, func(t *testing.T) {
				h, key, f := accountWriteFixture(t, "update", "watchdog")
				wantInvalidAccount(t, h, key, "update", updateStreamWaitBody(fields), field+": invalid", f)
				if _, raw := writtenAccount(t, f); string(raw) != watchdogAccount {
					t.Fatal("an invalid patch changed the file")
				}
			})
		}
	}
}

func TestStreamWaitWritesReportFirstEventWaitWhenBothAreInvalid(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"both out of range", `"event_gap_wait":0,"first_event_wait":3601`},
		{"first type, gap range", `"event_gap_wait":3601,"first_event_wait":1.5`},
		{"first range, gap type", `"event_gap_wait":"60","first_event_wait":0`},
		{"both type", `"event_gap_wait":true,"first_event_wait":{}`},
		{"both beyond int", `"event_gap_wait":99999999999999999999,"first_event_wait":99999999999999999999`},
	} {
		for _, action := range []string{"create", "update"} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				mode, body := "success", createStreamWaitBody(tc.fields)
				if action == "update" {
					mode, body = "watchdog", updateStreamWaitBody(tc.fields)
				}
				h, key, f := accountWriteFixture(t, action, mode)
				wantInvalidAccount(t, h, key, action, body, "first_event_wait: invalid", f)
			})
		}
	}
}

func TestStreamWaitCreateStoresValidAndNullValues(t *testing.T) {
	for _, tc := range []struct {
		fields     string
		first, gap time.Duration
	}{
		{`"first_event_wait":1,"event_gap_wait":3600`, time.Second, time.Hour},
		{`"event_gap_wait":120`, 0, 2 * time.Minute},
		{`"first_event_wait":null,"event_gap_wait":null`, 0, 0},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "create", "success")
			w := request(t, h, key, "POST", "/admin/v1/accounts/create", createStreamWaitBody(tc.fields), nil)
			if w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			_, raw := writtenAccount(t, f)
			got, err := config.ParseAccountBytes("a", raw)
			if err != nil || got.Watchdog.FirstEvent != tc.first || got.Watchdog.EventGap != tc.gap {
				t.Fatalf("stored file parses to %+v (%v), want first %v and gap %v", got.Watchdog, err, tc.first, tc.gap)
			}
		})
	}
}

func TestStreamWaitUpdateWithNullRemovesTheKey(t *testing.T) {
	for _, tc := range []struct {
		patch      string
		gone, kept string
		first, gap time.Duration
	}{
		{`"first_event_wait":null`, "first_event_wait", "event_gap_wait", 0, 2 * time.Minute},
		{`"event_gap_wait":null`, "event_gap_wait", "first_event_wait", time.Minute, 0},
	} {
		t.Run(tc.gone, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "update", "watchdog")
			w := request(t, h, key, "POST", "/admin/v1/accounts/update", updateStreamWaitBody(tc.patch), nil)
			if w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			doc, raw := writtenAccount(t, f)
			if _, present := doc[tc.gone]; present || strings.Contains(string(raw), tc.gone) {
				t.Fatalf("the stored file still carries %s: %s", tc.gone, raw)
			}
			if _, present := doc[tc.kept]; !present {
				t.Fatalf("the stored file lost %s: %s", tc.kept, raw)
			}
			got, err := config.ParseAccountBytes("a", raw)
			if err != nil || got.Watchdog.FirstEvent != tc.first || got.Watchdog.EventGap != tc.gap {
				t.Fatalf("reparsed waits %+v (%v), want first %v and gap %v", got.Watchdog, err, tc.first, tc.gap)
			}
		})
	}
	h, key, f := accountWriteFixture(t, "update", "watchdog")
	w := request(t, h, key, "POST", "/admin/v1/accounts/update", updateStreamWaitBody(`"first_event_wait":null,"event_gap_wait":null`), nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	doc, raw := writtenAccount(t, f)
	got, err := config.ParseAccountBytes("a", raw)
	if err != nil {
		t.Fatalf("reparsed: %v", err)
	}
	for _, field := range []string{"first_event_wait", "event_gap_wait"} {
		if _, present := doc[field]; present || strings.Contains(string(raw), field) {
			t.Fatalf("the stored file still carries %s: %s", field, raw)
		}
	}
	if got.Watchdog.FirstEvent != 0 || got.Watchdog.EventGap != 0 {
		t.Fatalf("reparsed waits %+v, want both unset", got.Watchdog)
	}
}

func TestStreamWaitTemplateAccounts(t *testing.T) {
	h, key, f := accountWriteFixture(t, "update", "template")
	w := request(t, h, key, "POST", "/admin/v1/accounts/update", updateStreamWaitBody(`"first_event_wait":30,"event_gap_wait":90`), nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	_, raw := writtenAccount(t, f)
	got, err := config.ParseAccountBytes("a", raw)
	if err != nil || !got.Template || got.Watchdog.FirstEvent != 30*time.Second || got.Watchdog.EventGap != 90*time.Second {
		t.Fatalf("template account %+v (%v)", got, err)
	}

	h, key, f = accountWriteFixture(t, "create", "success")
	w = request(t, h, key, "POST", "/admin/v1/accounts/create", `{"account":"a","definition":{"adapter":"up","template":true,"models":["m"],"event_gap_wait":90}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	_, raw = writtenAccount(t, f)
	got, err = config.ParseAccountBytes("a", raw)
	if err != nil || !got.Template || got.Watchdog.EventGap != 90*time.Second {
		t.Fatalf("created template account %+v (%v)", got, err)
	}

	h, key, f = accountWriteFixture(t, "update", "template")
	wantInvalidAccount(t, h, key, "update", updateStreamWaitBody(`"event_gap_wait":0`), "event_gap_wait: invalid", f)
}
