package redact

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
)

type secretHandler struct {
	next slog.Handler
}

func WrapHandler(h slog.Handler) slog.Handler {
	if h == nil {
		return nil
	}
	if _, wrapped := h.(*secretHandler); wrapped {
		return h
	}
	return &secretHandler{next: h}
}

func (h *secretHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *secretHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, ManagementSecrets(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a))
		return true
	})
	if err := h.next.Handle(ctx, clean); err != nil {
		return fmt.Errorf("redact log handle: %w", err)
	}
	return nil
}

func (h *secretHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = redactAttr(a)
	}
	return &secretHandler{next: h.next.WithAttrs(clean)}
}

func (h *secretHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &secretHandler{next: h.next.WithGroup(ManagementSecrets(name))}
}

func (h *secretHandler) Unwrap() slog.Handler { return h.next }

func (h *secretHandler) ReportTo(fn func(string, uint64)) {
	if counted, ok := h.next.(interface{ ReportTo(func(string, uint64)) }); ok {
		counted.ReportTo(fn)
	}
}

func redactAttr(a slog.Attr) slog.Attr {
	key := ManagementSecrets(a.Key)
	return slog.Attr{Key: key, Value: redactValue(a.Value)}
}

func redactValue(v slog.Value) slog.Value {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(ManagementSecrets(v.String()))
	case slog.KindGroup:
		group := v.Group()
		clean := make([]slog.Attr, len(group))
		for i, a := range group {
			clean[i] = redactAttr(a)
		}
		return slog.GroupValue(clean...)
	case slog.KindAny:
		return redactAny(v)
	default:
		return v
	}
}

func safeText(raw any, fn func() string) (text string, keepRaw, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			if rv := reflect.ValueOf(raw); rv.Kind() == reflect.Pointer && rv.IsNil() {
				keepRaw = true
				return
			}
			panicked = true
			text = fmt.Sprintf("!PANIC: %s", ManagementSecrets(fmt.Sprint(r)))
		}
	}()
	return fn(), false, false
}

func redactAny(v slog.Value) slog.Value {
	switch x := v.Any().(type) {
	case error:
		if x == nil {
			return v
		}
		text, keepRaw, panicked := safeText(x, x.Error)
		if keepRaw {
			return v
		}
		if panicked {
			return slog.StringValue(text)
		}
		if clean := ManagementSecrets(text); clean != text {
			return slog.StringValue(clean)
		}
	case fmt.Stringer:
		if x == nil {
			return v
		}
		text, keepRaw, panicked := safeText(x, x.String)
		if keepRaw {
			return v
		}
		if panicked {
			return slog.StringValue(text)
		}
		if clean := ManagementSecrets(text); clean != text {
			return slog.StringValue(clean)
		}
	case []string:
		changed := false
		for _, item := range x {
			if ManagementSecrets(item) != item {
				changed = true
				break
			}
		}
		if changed {
			out := make([]string, len(x))
			for i, item := range x {
				out[i] = ManagementSecrets(item)
			}
			return slog.AnyValue(out)
		}
	}
	return v
}
