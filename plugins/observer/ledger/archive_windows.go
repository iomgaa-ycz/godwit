package ledger

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func publishArchive(source, target string) (bool, error) {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return false, fmt.Errorf("ledger: encode archive source: %w", err)
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false, fmt.Errorf("ledger: encode archive target: %w", err)
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return false, fmt.Errorf("ledger: publish compressed day: %w", err)
	}
	return true, nil
}
