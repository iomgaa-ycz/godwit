package redact

import (
	"bytes"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

type logValuerSecret struct{ s string }

func (v logValuerSecret) LogValue() slog.Value { return slog.StringValue(v.s) }

type stringerSecret struct{ s string }

func (s stringerSecret) String() string { return s.s }

type derefErr struct{ msg string }

func (e *derefErr) Error() string { return e.msg }

type derefStringer struct{ msg string }

func (s *derefStringer) String() string { return s.msg }

type panicErr struct{ msg string }

func (e panicErr) Error() string { panic(e.msg) }

type panicStringer struct{ msg string }

func (s panicStringer) String() string { panic(s.msg) }

type panicValuer struct{ msg string }

func (v panicValuer) LogValue() slog.Value { panic(v.msg) }

type countedHandler struct {
	slog.Handler
	reported bool
}

func (c *countedHandler) ReportTo(fn func(string, uint64)) {
	c.reported = true
	fn("lines_sampled", 1)
}

func TestWrapHandlerRedactsSecretsAcrossAttributes(t *testing.T) {
	var buf bytes.Buffer
	base := &countedHandler{Handler: slog.NewJSONHandler(&buf, nil)}
	wrapped := WrapHandler(base)
	if WrapHandler(wrapped) != wrapped {
		t.Fatal("WrapHandler wrapped an already-wrapped handler")
	}
	if WrapHandler(nil) != nil {
		t.Fatal("WrapHandler(nil) returned non-nil")
	}
	var gotEvent string
	var gotCount uint64
	wrapped.(interface{ ReportTo(func(string, uint64)) }).ReportTo(func(event string, n uint64) {
		gotEvent, gotCount = event, n
	})
	if !base.reported || gotEvent != "lines_sampled" || gotCount != 1 {
		t.Fatalf("ReportTo not forwarded: %v %q %d", base.reported, gotEvent, gotCount)
	}

	gwk := "gwk_1234567890abcdef"
	gwa := "gwa_fedcba0987654321"
	log := slog.New(wrapped).With("preset", gwk).WithGroup("nested")
	log.Info("msg "+gwk,
		"plain", gwa,
		"err", errors.New("bad "+gwk),
		"stringer", stringerSecret{s: "str " + gwa},
		"valuer", logValuerSecret{s: "val " + gwk},
		"list", []string{"ok", gwa},
		slog.Group("inner", "k", gwk, "safe", "keep-me"),
	)

	out := buf.String()
	for _, secret := range []string{gwk, gwa} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret leaked in log output: %s", out)
		}
	}
	if !strings.Contains(out, "keep-me") || !strings.Contains(out, Masked) {
		t.Fatalf("unexpected log output: %s", out)
	}
}

func TestWrapHandlerHandlesTypedNilAndPanicsSafely(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(WrapHandler(slog.NewJSONHandler(&buf, nil)))
	gwk := "gwk_1234567890abcdef"
	gwa := "gwa_fedcba0987654321"
	var nilErr *derefErr
	var nilStr *derefStringer
	var nilURL *url.URL

	log.With("with_err", nilErr).Info("typed-nil-and-panic",
		"err", nilErr,
		"str", nilStr,
		"url", nilURL,
		slog.Group("grp", "err", nilErr, "str", nilStr),
		"panic_err", panicErr{msg: "boom " + gwk},
		"panic_str", panicStringer{msg: "boom " + gwa},
		"panic_val", panicValuer{msg: "boom " + gwk},
	)

	out := buf.String()
	for _, secret := range []string{gwk, gwa} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret leaked from panic log value: %s", out)
		}
	}
	for _, want := range []string{`"with_err":"<nil>"`, `"err":"<nil>"`, `"str":null`, `"url":null`, `"!PANIC: boom ` + Masked + `"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in typed-nil/panic output: %s", want, out)
		}
	}
}
