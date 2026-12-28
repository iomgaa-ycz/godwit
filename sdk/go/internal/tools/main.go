package main

import (
	"errors"
	"fmt"
	"os"
)

var errUsage = errors.New("usage: tools generate <openapi.yaml> <output.go> | tools validate <openapi.yaml>")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tools:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 3 && args[0] == "generate":
		return writeTypes(args[1], args[2])
	case len(args) == 2 && args[0] == "validate":
		return validate(args[1], os.Stdin, os.Stdout)
	}
	return errUsage
}

func writeTypes(contract, output string) error {
	document, err := readContract(contract)
	if err != nil {
		return err
	}
	source, err := generate(document)
	if err != nil {
		return err
	}
	if err := os.WriteFile(output, source, 0o644); err != nil { //nolint:gosec
		return fmt.Errorf("write the generated types: %w", err)
	}
	return nil
}
