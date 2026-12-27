package codex

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQuotaPlaceholderHeaders(t *testing.T) {
	for _, kind := range []string{"primary", "secondary"} {
		for _, tc := range []struct {
			name  string
			vals  [4]string
			valid bool
		}{
			{"zero", [4]string{"0", "0", "", "0"}, true},
			{"signed zero", [4]string{"-0.0", "0", "", "0"}, true},
			{"exponent zero", [4]string{"+0.00e-9999", "0", "", "0"}, true},
			{"hex zero", [4]string{"-0x0_0.0p+9999", "0", "", "0"}, true},
			{"missing optional", [4]string{"0", "", "", ""}, true},
			{"whitespace", [4]string{" 0 ", " 0 ", " \t ", " 0 "}, true},
			{"all blank", [4]string{" \t", " ", "\t", " "}, true},
			{"positive used", [4]string{"1", "0", "", "0"}, false},
			{"positive underflow", [4]string{"1e-999", "0", "", "0"}, false},
			{"negative underflow", [4]string{"-1e-999", "0", "", "0"}, false},
			{"rounded underflow", [4]string{"2e-324", "0", "", "0"}, false},
			{"hex underflow", [4]string{"0x1ep-9999", "0", "", "0"}, false},
			{"negative hex underflow", [4]string{"-0x1p-9999", "0", "", "0"}, false},
			{"underflow valid span", [4]string{"-1e-999", "10080", "", "0"}, false},
			{"missing used", [4]string{"", "0", "", "0"}, false},
			{"bad used", [4]string{"NaN", "0", "", "0"}, false},
			{"fraction length", [4]string{"0", "0.0", "", "0"}, false},
			{"negative length", [4]string{"0", "-1", "", "0"}, false},
			{"present reset", [4]string{"0", "0", "0", "0"}, false},
			{"positive after", [4]string{"0", "0", "", "1"}, false},
			{"bad after", [4]string{"0", "0", "", "bad"}, false},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				h := http.Header{}
				other := "primary"
				if kind == other {
					other = "secondary"
				}
				h.Set("x-codex-"+other+"-used-percent", "27")
				h.Set("x-codex-"+other+"-window-minutes", "10080")
				for i, field := range []string{"used-percent", "window-minutes", "reset-at", "reset-after-seconds"} {
					if tc.vals[i] != "" || tc.name == "whitespace" {
						h.Set("x-codex-"+kind+"-"+field, tc.vals[i])
					}
				}
				var logs bytes.Buffer
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
				defer slog.SetDefault(old)
				a := &adapter{}
				now := time.Unix(1900000000, 0)
				q := a.headerQuota(context.Background(), h, h, now)
				if tc.valid {
					if q == nil || q.Complete || len(q.Windows) != 1 || q.Windows[0].Name != "7 days" || q.Windows[0].Used != 27 || !q.ObservedAt.Equal(now) || contract.ValidateQuota(*q) != nil {
						t.Fatal("valid window lost", q)
					}
					if a.invalidQuota.Load() != 0 || logs.Len() != 0 {
						t.Fatal("placeholder warned or counted")
					}
				} else if q != nil || a.invalidQuota.Load() != 1 || !strings.Contains(logs.String(), "invalid codex response quota") {
					t.Fatal("invalid window was not rejected atomically")
				}
			})
		}
	}
	for _, h := range []http.Header{
		{"X-Codex-Primary-Used-Percent": {"0"}, "X-Codex-Secondary-Used-Percent": {"0"}},
		{"X-Codex-Primary-Reset-At": {" \t"}},
	} {
		a := &adapter{}
		if q := a.headerQuota(context.Background(), h, h, time.Now()); q != nil || a.invalidQuota.Load() != 0 {
			t.Fatal("empty windows created a signal or warning")
		}
	}
	h := http.Header{"X-Codex-Primary-Used-Percent": {" 27 "}, "X-Codex-Primary-Window-Minutes": {" 10080 "}, "X-Codex-Primary-Reset-At": {" \t "}, "X-Codex-Primary-Reset-After-Seconds": {" 60 "}}
	now := time.Unix(1900000000, 0)
	ws, err := headerWindows(h, now)
	if err != nil || len(ws) != 1 || !ws[0].Resets.Equal(now.Add(time.Minute)) {
		t.Fatal("empty reset did not use fallback", ws, err)
	}
}

func TestQuotaPlaceholderQuery(t *testing.T) {
	for _, name := range []string{"primary_window", "secondary_window"} {
		for _, tc := range []struct {
			body  string
			valid bool
		}{
			{`{"used_percent":0}`, true},
			{`{"used_percent":0,"limit_window_seconds":0,"reset_at":0,"reset_after_seconds":0}`, true},
			{`{"used_percent":-0.0,"limit_window_seconds":0e0,"reset_at":0.0}`, true},
			{`null`, true},
			{`{"used_percent":1,"limit_window_seconds":0}`, false},
			{`{"used_percent":1}`, false},
			{`{"used_percent":null}`, false},
			{`{"used_percent":0,"limit_window_seconds":null}`, false},
			{`{"used_percent":0,"reset_at":null}`, false},
			{`{"used_percent":0,"reset_after_seconds":null}`, false},
			{`{"used_percent":0,"reset_at":1}`, false},
			{`{"used_percent":0,"reset_after_seconds":-1}`, false},
			{`{"used_percent":0,"limit_window_seconds":"0"}`, false},
			{`{"used_percent":0,"limit_window_seconds":false}`, false},
			{`{"used_percent":1e-999,"limit_window_seconds":0}`, false},
			{`{"used_percent":1e-999,"limit_window_seconds":604800}`, false},
			{`{"used_percent":-1e-999,"limit_window_seconds":604800}`, false},
			{`{"used_percent":2e-324,"limit_window_seconds":604800}`, false},
		} {
			t.Run(name+"/"+tc.body, func(t *testing.T) {
				other := "primary_window"
				if name == other {
					other = "secondary_window"
				}
				body := fmt.Sprintf(`{"rate_limit":{%q:%s,%q:{"used_percent":27,"limit_window_seconds":604800}}}`, name, tc.body, other)
				now := time.Unix(1900000000, 0)
				q, err := quotaBody([]byte(body), now)
				if tc.valid {
					if err != nil || !q.Complete || len(q.Windows) != 1 || q.Windows[0].Name != "7 days" || q.Windows[0].Used != 27 || !q.ObservedAt.Equal(now) || contract.ValidateQuota(q) != nil {
						t.Fatal(q, err)
					}
				} else if err == nil || len(q.Windows) != 0 {
					t.Fatal("invalid query produced a usable signal")
				}
			})
		}
	}
	if _, err := quotaBody([]byte(`{"rate_limit":{"primary_window":{"used_percent":0},"secondary_window":{"used_percent":0,"limit_window_seconds":0}}}`), time.Now()); err == nil {
		t.Fatal("all placeholders accepted as a complete empty signal")
	}
}
