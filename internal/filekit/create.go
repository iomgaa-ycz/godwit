package filekit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var removeCreateTemp = os.Remove

func CreateFile(p string, b []byte, perm fs.FileMode) (published bool, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return false, fmt.Errorf("create a temp file for %s: %w", p, err)
	}
	defer func() {
		if removeErr := removeCreateTemp(tmp.Name()); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove temporary file: %w", removeErr))
		}
	}()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Link(tmp.Name(), p)
	}
	if err != nil {
		return false, fmt.Errorf("create %s: %w", p, err)
	}
	return true, nil
}
