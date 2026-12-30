package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/plugins/meter/pricing"
)

const (
	catalogAnswer = `{"openai": {"name": "OpenAI", "models": {"gpt-made-up": {"id": "gpt-made-up", "cost": {"input": 111, "output": 222.5}}}},
		"reseller": {"models": {"gpt-made-up": {"cost": {"input": 1, "output": 1}}}}}`
	ratesAnswer = `<Envelope><Cube><Cube time='2031-02-28'><Cube currency='USD' rate='2'/><Cube currency='AUD' rate='3'/><Cube currency='CAD' rate='3'/>
		<Cube currency='CHF' rate='3'/><Cube currency='CNY' rate='14'/><Cube currency='GBP' rate='3'/><Cube currency='HKD' rate='3'/>
		<Cube currency='INR' rate='3'/><Cube currency='JPY' rate='3'/><Cube currency='KRW' rate='3'/><Cube currency='SGD' rate='3'/>
		<Cube currency='ZZZ' rate='3'/></Cube></Cube></Envelope>`
)

func TestTheSnapshotDependsOnlyOnTheSavedAnswers(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	for name, text := range map[string]string{"catalog": catalogAnswer, "rates": ratesAnswer, "broken": ratesAnswer[:200]} {
		if err := os.WriteFile(at(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := func(rates, ratesAt, out string) []string {
		return []string{
			"-catalog", at("catalog"), "-catalog-fetched-at", "2031-03-01T01:02:03Z",
			"-rates", at(rates), "-rates-fetched-at", ratesAt, "-out", out,
		}
	}
	const fetched = "2031-03-01T02:00:00+01:00"
	var summary bytes.Buffer
	for _, name := range []string{"first", "second"} {
		if err := run(args("rates", fetched, at(name)), &summary, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	first, err := os.ReadFile(at("first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(at("second"))
	if err != nil || !bytes.Equal(first, second) {
		t.Errorf("the second run differs, %v", err)
	}
	s, err := pricing.ParseSnapshot(first)
	if err != nil || len(s.Catalog.Entries) != 1 || s.Catalog.Entries[0].Output != 222_500_000 || s.Rates.PerUSD["CNY"] != 7_000_000 ||
		s.CatalogOrigin.URL != pricing.CatalogURL || s.RatesOrigin.URL != pricing.RatesURL || s.RatesOrigin.FetchedAt.Format("15:04") != "01:00" {
		t.Errorf("snapshot = %+v, %v", s, err)
	}
	if !strings.HasPrefix(summary.String(), "1 models, 11 exchange rates of 2031-02-28\nsha256 ") {
		t.Errorf("summary = %q", summary.String())
	}
	for name, bad := range map[string][]string{
		"no arguments": nil, "no output": args("rates", fetched, ""), "a stray argument": append(args("rates", fetched, at("bad")), "x"),
		"no time": args("rates", "", at("bad")), "no file": args("missing", fetched, at("bad")), "a torn answer": args("broken", fetched, at("bad")),
	} {
		if err := run(bad, io.Discard, io.Discard); err == nil {
			t.Errorf("%s is accepted", name)
		}
		if _, err := os.Stat(at("bad")); err == nil {
			t.Errorf("%s leaves a file", name)
		}
	}
}
