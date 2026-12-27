package hook_test

import (
	"maps"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestAddUsage(t *testing.T) {
	cases := []struct {
		name string
		a, b contract.Usage
		want contract.Usage
	}{
		{name: "nil"},
		{name: "left only", a: tokens(7), want: tokens(7)},
		{name: "right only", b: tokens(11), want: tokens(11)},
		{
			name: "overlapping and distinct measures",
			a: contract.Usage{
				"input":  {Value: 7, Source: contract.SourceMeasured},
				"output": {Value: 2, Source: contract.SourceEstimated},
			},
			b: contract.Usage{
				"input": {Value: 11, Source: contract.SourceMeasured},
				"cost":  {Source: contract.SourceUnavailable},
			},
			want: contract.Usage{
				"input":  {Value: 18, Source: contract.SourceMeasured},
				"output": {Value: 2, Source: contract.SourceEstimated},
				"cost":   {Source: contract.SourceUnavailable},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := maps.Clone(tc.a), maps.Clone(tc.b)
			got := hook.AddUsage(tc.a, tc.b)
			if !maps.Equal(got, tc.want) {
				t.Fatalf("usage = %v, want %v", got, tc.want)
			}
			if !maps.Equal(tc.a, a) || !maps.Equal(tc.b, b) {
				t.Fatal("arguments changed")
			}
			got["input"] = contract.Quantity{Value: 99, Source: contract.SourceEstimated}
			if !maps.Equal(tc.a, a) || !maps.Equal(tc.b, b) {
				t.Fatal("result aliases an argument")
			}
		})
	}

	sources := []struct {
		source contract.Source
		value  float64
	}{
		{contract.SourceMeasured, 7},
		{contract.SourceEstimated, 11},
		{contract.SourceUnavailable, 0},
	}
	wantSources := [][]contract.Source{
		{contract.SourceMeasured, contract.SourceEstimated, contract.SourceMeasured},
		{contract.SourceEstimated, contract.SourceEstimated, contract.SourceEstimated},
		{contract.SourceMeasured, contract.SourceEstimated, contract.SourceUnavailable},
	}
	wantValues := [][]float64{{14, 18, 7}, {18, 22, 11}, {7, 11, 0}}
	for i, a := range sources {
		for j, b := range sources {
			t.Run(string(a.source)+"+"+string(b.source), func(t *testing.T) {
				left := contract.Usage{"input": {Value: a.value, Source: a.source}}
				right := contract.Usage{"input": {Value: b.value, Source: b.source}}
				got := hook.AddUsage(left, right)
				want := contract.Quantity{Value: wantValues[i][j], Source: wantSources[i][j]}
				if got["input"] != want {
					t.Fatalf("input = %v, want %v", got["input"], want)
				}
				if left["input"].Value != a.value || right["input"].Value != b.value {
					t.Fatal("arguments changed")
				}
			})
		}
	}
}

func TestTallyNextSend(t *testing.T) {
	f := newMeters(t, 1, nil)
	tally := f.g.NewTally("up", measures)
	if tally.Usage() != nil {
		t.Fatalf("initial usage = %v, want nil", tally.Usage())
	}
	tally.NextSend()
	if tally.Usage() != nil {
		t.Fatalf("empty send usage = %v, want nil", tally.Usage())
	}
	for _, amount := range []float64{7, 9, 0} {
		if v := tally.Event(contract.Event{Class: contract.EventMetadata, Usage: tokens(amount)}); v.Kind != hook.VerdictOK {
			t.Fatalf("metadata: %v", v)
		}
	}
	if !maps.Equal(tally.Usage(), tokens(9)) {
		t.Fatalf("one send = %v, want input 9", tally.Usage())
	}
	tally.NextSend()
	if !maps.Equal(tally.Usage(), tokens(9)) {
		t.Fatalf("between sends = %v, want input 9", tally.Usage())
	}
	if v := tally.Event(contract.Event{Class: contract.EventUsage, Usage: tokens(11)}); v.Kind != hook.VerdictOK {
		t.Fatalf("usage: %v", v)
	}
	if v := tally.Reported(hook.Verdict{Usage: tokens(0)}); v.Kind != hook.VerdictOK {
		t.Fatalf("reported zero: %v", v)
	}
	if !maps.Equal(tally.Usage(), tokens(20)) {
		t.Fatalf("two sends = %v, want input 20", tally.Usage())
	}
	tally.NextSend()
	if v := tally.Reported(hook.Verdict{Usage: contract.Usage{
		"input": {Value: 3, Source: contract.SourceEstimated},
	}}); v.Kind != hook.VerdictOK {
		t.Fatalf("failed send usage: %v", v)
	}
	want := contract.Usage{"input": {Value: 23, Source: contract.SourceEstimated}}
	if !maps.Equal(tally.Usage(), want) {
		t.Fatalf("three sends = %v, want %v", tally.Usage(), want)
	}
	if v := tally.Event(contract.Event{Class: contract.EventUsage, Usage: contract.Usage{
		"undeclared": {Value: 5, Source: contract.SourceMeasured},
	}}); v.Kind != hook.VerdictInternal {
		t.Fatalf("invalid usage: %v, want internal", v)
	}
	if !maps.Equal(tally.Usage(), want) {
		t.Fatalf("invalid usage changed tally: %v", tally.Usage())
	}
	tally.NextSend()
	tally.NextSend()
	if !maps.Equal(tally.Usage(), want) {
		t.Fatalf("empty sends changed tally: %v", tally.Usage())
	}
}
