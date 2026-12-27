package sse

import (
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
)

func readAll(t *testing.T, stream string) []string {
	t.Helper()
	rd := NewReader(strings.NewReader(stream))
	var out []string
	for {
		_, data, err := rd.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		out = append(out, data)
	}
}

func TestSSESmallStreamAllocatesLittle(t *testing.T) {
	stream := strings.Repeat(`data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\n", 3) + "data: [DONE]\n\n"
	const runs = 200
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range runs {
		rd := NewReader(strings.NewReader(stream))
		for {
			if _, _, err := rd.Next(); err != nil {
				break
			}
		}
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / runs; per > 8<<10 {
		t.Fatalf("reading a four-frame stream allocates %d bytes, want at most %d", per, 8<<10)
	}
}

func TestSSELinesLongerThanTheFirstBuffer(t *testing.T) {
	for _, n := range []int{4095, 4096, 4097, 64 << 10, 64<<10 + 1, 1 << 20} {
		line := strings.Repeat("x", n)
		got := readAll(t, "data: "+line+"\n\ndata: tail\n\n")
		if len(got) != 2 || got[0] != line || got[1] != "tail" {
			t.Fatalf("a %d-byte data line came back as %d frames", n, len(got))
		}
	}
}
