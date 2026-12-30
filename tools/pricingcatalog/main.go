package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/plugins/meter/pricing"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "pricingcatalog:", err)
		}
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("pricingcatalog", flag.ContinueOnError)
	flags.SetOutput(stderr)
	catalogFile := flags.String("catalog", "", "saved answer of "+pricing.CatalogURL)
	catalogAt := flags.String("catalog-fetched-at", "", "when it was fetched, in RFC 3339")
	ratesFile := flags.String("rates", "", "saved answer of "+pricing.RatesURL)
	ratesAt := flags.String("rates-fetched-at", "", "when it was fetched, in RFC 3339")
	out := flags.String("out", "", "snapshot file to write")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("read the arguments: %w", err)
	}
	if *out == "" || flags.NArg() != 0 {
		return errors.New("-out is required and nothing may follow the flags")
	}
	catalog, err := saved(pricing.CatalogURL, *catalogFile, *catalogAt)
	if err != nil {
		return fmt.Errorf("-catalog: %w", err)
	}
	rates, err := saved(pricing.RatesURL, *ratesFile, *ratesAt)
	if err != nil {
		return fmt.Errorf("-rates: %w", err)
	}
	data, err := pricing.BuildSnapshot(catalog, rates)
	if err != nil {
		return fmt.Errorf("build the snapshot: %w", err)
	}
	snapshot, err := pricing.ParseSnapshot(data)
	if err != nil {
		return fmt.Errorf("check the snapshot: %w", err)
	}
	if err := filekit.WriteFile(*out, data, 0o644); err != nil {
		return fmt.Errorf("write the snapshot: %w", err)
	}
	if _, err := fmt.Fprintf(stdout, "%d models, %d exchange rates of %s\nsha256 %x\n",
		len(snapshot.Catalog.Entries), len(snapshot.Rates.PerUSD), snapshot.Rates.Date.Format(time.DateOnly), sha256.Sum256(data)); err != nil {
		return fmt.Errorf("write the summary: %w", err)
	}
	return nil
}

func saved(url, name, at string) (pricing.Response, error) {
	fetchedAt, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return pricing.Response{}, fmt.Errorf("read the time of the fetch: %w", err)
	}
	body, err := os.ReadFile(filepath.Clean(name))
	if err != nil {
		return pricing.Response{}, fmt.Errorf("read the saved answer: %w", err)
	}
	return pricing.Response{URL: url, FetchedAt: fetchedAt, Body: body}, nil
}
