package contract_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func header(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Add(kv[i], kv[i+1])
	}
	return h
}

func TestParseControlsAbsent(t *testing.T) {
	t.Parallel()
	c, err := contract.ParseControls(header("Content-Type", "application/json"))
	if err != nil || c != (contract.Controls{}) {
		t.Errorf("ParseControls = %+v, %v; want all unset", c, err)
	}
}

func TestParseControlsValid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		h    http.Header
		want contract.Controls
	}{
		{header("X-Godwit-Policy", " experiment "), contract.Controls{Policy: "experiment"}},
		{header("X-Godwit-Deadline", "30"), contract.Controls{Deadline: 30 * time.Second}},
		{header("X-Godwit-Deadline", "2.5"), contract.Controls{Deadline: 2500 * time.Millisecond}},
		{header("X-Godwit-Deadline", " 30 "), contract.Controls{Deadline: 30 * time.Second}},
		{header("X-Godwit-Cache-Namespace", "exp-1"), contract.Controls{CacheNamespace: "exp-1"}},
		{header("X-Godwit-Cache-Namespace", " exp-1 "), contract.Controls{CacheNamespace: "exp-1"}},
		{header("X-Godwit-Cache-Bypass", "true"), contract.Controls{CacheBypass: true}},
		{header("X-Godwit-Cache-Bypass", "TRUE"), contract.Controls{CacheBypass: true}},
		{header("X-Godwit-Cache-Bypass", " True "), contract.Controls{CacheBypass: true}},
		{header("X-Godwit-Cache-Bypass", "false"), contract.Controls{CacheBypass: false}},
	} {
		got, err := contract.ParseControls(tc.h)
		if err != nil || got != tc.want {
			t.Errorf("ParseControls(%v) = %+v, %v; want %+v", tc.h, got, err, tc.want)
		}
	}
}

func TestParseControlsNameAnyCase(t *testing.T) {
	t.Parallel()
	h := http.Header{}
	h.Add("x-godwit-deadline", "30")
	got, err := contract.ParseControls(h)
	if err != nil || got.Deadline != 30*time.Second {
		t.Errorf("ParseControls(%v) = %+v, %v; want a 30s deadline", h, got, err)
	}
}

func TestParseControlsInvalid(t *testing.T) {
	t.Parallel()
	for name, h := range map[string]http.Header{
		"policy empty":         header(contract.HeaderPolicy, ""),
		"policy blank":         header(contract.HeaderPolicy, "  "),
		"policy twice":         header(contract.HeaderPolicy, "experiment", contract.HeaderPolicy, "online"),
		"deadline 0":           header("X-Godwit-Deadline", "0"),
		"deadline -1":          header("X-Godwit-Deadline", "-1"),
		"deadline abc":         header("X-Godwit-Deadline", "abc"),
		"deadline NaN":         header("X-Godwit-Deadline", "NaN"),
		"deadline Inf":         header("X-Godwit-Deadline", "Inf"),
		"deadline overflow":    header("X-Godwit-Deadline", "1e300"),
		"deadline hexadecimal": header("X-Godwit-Deadline", "0x1p4"),
		"deadline empty":       header("X-Godwit-Deadline", ""),
		"deadline rounds to 0": header("X-Godwit-Deadline", "1e-12"),
		"namespace empty":      header("X-Godwit-Cache-Namespace", ""),
		"namespace blank":      header("X-Godwit-Cache-Namespace", "   "),
		"bypass yes":           header("X-Godwit-Cache-Bypass", "yes"),
		"bypass 1":             header("X-Godwit-Cache-Bypass", "1"),
		"bypass empty":         header("X-Godwit-Cache-Bypass", ""),
		"deadline twice":       header("X-Godwit-Deadline", "30", "X-Godwit-Deadline", "30"),
		"namespace twice":      header("X-Godwit-Cache-Namespace", "a", "x-godwit-cache-namespace", "b"),
	} {
		if c, err := contract.ParseControls(h); err == nil {
			t.Errorf("%s: ParseControls(%v) = %+v, want an error", name, h, c)
		}
	}
}
