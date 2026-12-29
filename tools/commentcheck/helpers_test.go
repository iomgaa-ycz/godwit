package main

import (
	"fmt"
	"os"
)

func checkFiles(paths []string) ([]finding, error) {
	return checkSources(paths, nil, false)
}

func checkFile(path string) ([]finding, bool, error) {
	source, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, false, fmt.Errorf("read Go source: %w", err)
	}
	result := &scan{path: path, language: languageGo}
	embeds, err := scanGo(result, source)
	return result.findings, embeds, err
}
