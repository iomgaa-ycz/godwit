package main

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCredentialSynchronousPipeCancellation(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			var readHandle, writeHandle windows.Handle
			if err := windows.CreatePipe(&readHandle, &writeHandle, nil, 0); err != nil {
				t.Fatal(err)
			}
			input := os.NewFile(uintptr(readHandle), "test-only-credential-reader")
			writer := os.NewFile(uintptr(writeHandle), "test-only-credential-writer")
			checkCredentialReadCancellation(t, input, writer, terminal)
		})
	}
}
