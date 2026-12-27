package config

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

const wdMin = `{"adapter":"some-adapter","models":["m"]}`

var wdRejectedValues = []string{
	`0`, `-1`, `3601`, `1.5`, `1.0`, `1e2`, `"60"`, `true`, `{}`, `[]`,
	`99999999999999999999`, `9223372036854775808`,
}

func wdBody(fields string) string {
	if fields == "" {
		return wdMin
	}
	return `{"adapter":"some-adapter","models":["m"],` + fields + `}`
}

func wdPaths(t *testing.T, body string) map[string]error {
	t.Helper()
	dir := acctDir(t)
	path := acctPut(t, dir, "a.json", body)
	_, _, loadErr := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	_, _, readErr := ReadAccount(path)
	_, writeErr := ParseAccountBytes("a", []byte(body))
	return map[string]error{"start": loadErr, "reload": readErr, "write": writeErr}
}

func wdAccounts(t *testing.T, body string) map[string]account.Account {
	t.Helper()
	dir := acctDir(t)
	path := acctPut(t, dir, "a.json", body)
	loaded, _, loadErr := LoadAccounts(dir, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	read, _, readErr := ReadAccount(path)
	written, writeErr := ParseAccountBytes("a", []byte(body))
	out := map[string]account.Account{}
	if loadErr != nil || readErr != nil || writeErr != nil || len(loaded) != 1 {
		t.Fatalf("%s: start=%v reload=%v write=%v", body, loadErr, readErr, writeErr)
	}
	out["start"], out["reload"], out["write"] = loaded[0], read, written
	return out
}

func TestStreamWaitsAccepted(t *testing.T) {
	for _, tc := range []struct {
		fields     string
		first, gap time.Duration
	}{
		{`"first_event_wait":1,"event_gap_wait":3600`, time.Second, 3600 * time.Second},
		{`"first_event_wait":3600,"event_gap_wait":1`, 3600 * time.Second, time.Second},
		{`"first_event_wait":120`, 2 * time.Minute, 0},
		{`"event_gap_wait":120`, 0, 2 * time.Minute},
		{`"first_event_wait":null,"event_gap_wait":null`, 0, 0},
		{`"first_event_wait":null,"event_gap_wait":60`, 0, time.Minute},
		{``, 0, 0},
		{`"template":true,"first_event_wait":30,"event_gap_wait":90`, 30 * time.Second, 90 * time.Second},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			for name, a := range wdAccounts(t, wdBody(tc.fields)) {
				if a.Watchdog.FirstEvent != tc.first || a.Watchdog.EventGap != tc.gap {
					t.Errorf("%s: waits = %+v, want first %v and gap %v", name, a.Watchdog, tc.first, tc.gap)
				}
			}
		})
	}
}

func TestStreamWaitsRejected(t *testing.T) {
	for field, want := range map[string]error{"first_event_wait": ErrFirstEventWait, "event_gap_wait": ErrEventGapWait} {
		for _, raw := range wdRejectedValues {
			t.Run(field+"/"+raw, func(t *testing.T) {
				body := wdBody(`"` + field + `":` + raw)
				for name, err := range wdPaths(t, body) {
					if !errors.Is(err, want) {
						t.Fatalf("%s: %v, want %v", name, err, want)
					}
					if name == "write" {
						continue
					}
					for _, word := range []string{field, "whole number of seconds", "1 to 3600"} {
						if !strings.Contains(err.Error(), word) {
							t.Errorf("%s: error %q lacks %q", name, err, word)
						}
					}
				}
			})
		}
	}
}

func TestStreamWaitsReportsFirstEventWaitFirst(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"both out of range, gap first", `"event_gap_wait":0,"first_event_wait":3601`},
		{"both out of range, first first", `"first_event_wait":3601,"event_gap_wait":0`},
		{"first type, gap range, gap first", `"event_gap_wait":3601,"first_event_wait":1.5`},
		{"first type, gap range, first first", `"first_event_wait":1.5,"event_gap_wait":3601`},
		{"first range, gap type, gap first", `"event_gap_wait":"60","first_event_wait":0`},
		{"first range, gap type, first first", `"first_event_wait":0,"event_gap_wait":"60"`},
		{"both type, gap first", `"event_gap_wait":true,"first_event_wait":{}`},
		{"both type, first first", `"first_event_wait":{},"event_gap_wait":true`},
		{"both type, gap is an array", `"event_gap_wait":[],"first_event_wait":[]`},
		{"both beyond int", `"event_gap_wait":99999999999999999999,"first_event_wait":99999999999999999999`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, err := range wdPaths(t, wdBody(tc.fields)) {
				if !errors.Is(err, ErrFirstEventWait) {
					t.Fatalf("%s: %v, want the first_event_wait rule", name, err)
				}
				if errors.Is(err, ErrEventGapWait) {
					t.Fatalf("%s: %v also matched the event_gap_wait rule", name, err)
				}
			}
		})
	}
}

func TestStreamWaitsMessagesAreFieldLevel(t *testing.T) {
	for field, want := range map[string]string{"first_event_wait": "first_event_wait: invalid", "event_gap_wait": "event_gap_wait: invalid"} {
		for _, raw := range wdRejectedValues {
			body := wdBody(`"` + field + `":` + raw)
			_, err := ParseAccountBytes("a", []byte(body))
			var invalid *AccountValidationError
			if !errors.As(err, &invalid) || invalid.Message != want {
				t.Fatalf("%s: %v, want message %q", body, err, want)
			}
		}
	}
	for _, fields := range []string{`"event_gap_wait":0,"first_event_wait":3601`, `"event_gap_wait":true,"first_event_wait":{}`} {
		_, err := ParseAccountBytes("a", []byte(wdBody(fields)))
		var invalid *AccountValidationError
		if !errors.As(err, &invalid) || invalid.Message != "first_event_wait: invalid" {
			t.Fatalf("%s: %v, want first_event_wait: invalid", fields, err)
		}
	}
}

func TestStreamWaitsLeavesOtherFieldsAlone(t *testing.T) {
	for _, tc := range []struct{ body, word string }{
		{`{"adapter":"some-adapter","models":"m","first_event_wait":1.5}`, "models must be a list"},
		{`{"adapter":"some-adapter","models":["m"],"weight":1001,"event_gap_wait":0}`, "weight"},
	} {
		for name, err := range wdPaths(t, tc.body) {
			if errors.Is(err, ErrFirstEventWait) || errors.Is(err, ErrEventGapWait) {
				t.Fatalf("%s: %v, want the existing rule", name, err)
			}
			if name == "write" {
				continue
			}
			if !strings.Contains(err.Error(), tc.word) {
				t.Fatalf("%s: %v, want it to mention %q", name, err, tc.word)
			}
		}
	}
}
