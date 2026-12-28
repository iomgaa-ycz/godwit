package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

var errUsage = errors.New("usage: sdkparity <api directory> <report.json> [report.json ...]")

func main() {
	differences, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sdkparity:", err)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) (int, error) {
	if len(args) < 2 {
		return 0, errUsage
	}
	want, err := readContract(os.DirFS(args[0]))
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(out, "contract: %d operations, %d reason codes, %d cases, %d scenarios\n",
		len(want.Operations), len(want.ReasonCodes), len(want.Passed), len(want.Scenarios)); err != nil {
		return 0, fmt.Errorf("write summary: %w", err)
	}
	total := 0
	languages := map[string]string{}
	for _, name := range args[1:] {
		got, err := readReportFile(name)
		if err != nil {
			return 0, err
		}
		differences := compare(want, got)
		if other, ok := languages[got.Language]; ok {
			differences = append(differences, fmt.Sprintf("language %s is already reported by %s", got.Language, other))
		}
		languages[got.Language] = name
		total += len(differences)
		if _, err := fmt.Fprintf(out, "%s: %d differences, %d skipped\n", got.Language, len(differences), len(got.Skipped)); err != nil {
			return 0, fmt.Errorf("write result: %w", err)
		}
		for _, difference := range differences {
			if _, err := fmt.Fprintln(out, "  "+difference); err != nil {
				return 0, fmt.Errorf("write difference: %w", err)
			}
		}
	}
	return total, nil
}

func readReportFile(name string) (report, error) {
	file, err := os.Open(name) //nolint:gosec
	if err != nil {
		return report{}, fmt.Errorf("open report: %w", err)
	}
	defer func() { _ = file.Close() }()
	got, err := decodeReport(file)
	if err != nil {
		return report{}, fmt.Errorf("read report %s: %w", name, err)
	}
	return got, nil
}

func readFile(root fs.FS, name string) ([]byte, error) {
	content, err := fs.ReadFile(root, name)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return content, nil
}
