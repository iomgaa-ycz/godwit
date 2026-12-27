package filekit

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Valid func(b []byte) error

func Bak(path string) string { return path + ".bak" }

var ErrUnreadable = errors.New("unreadable")

type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("%s can't be read (%v) and has no good backup", e.Path, e.Err)
}

func (e *UnreadableError) Unwrap() []error { return []error{ErrUnreadable, e.Err} }

func Read(path string, valid Valid) (data []byte, why string, err error) {
	b, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, "", fmt.Errorf("read: %w", err)
	}
	verr := valid(b)
	if verr == nil {
		return b, "", nil
	}
	why = describe(b, verr)
	bak, berr := os.ReadFile(Bak(path))
	if berr == nil && valid(bak) == nil {
		return bak, why, nil
	}
	cause := errors.New(why)
	if berr != nil && !errors.Is(berr, fs.ErrNotExist) {
		cause = fmt.Errorf("%s, and its backup can't be read: %w", why, berr)
	}
	return nil, "", &UnreadableError{Path: path, Err: cause}
}

func describe(b []byte, verr error) string {
	switch {
	case len(bytes.Trim(b, "\x00")) == 0 && len(b) > 0:
		return strconv.Itoa(len(b)) + " bytes, every one zero"
	case len(bytes.TrimSpace(b)) == 0:
		return "it is empty"
	}
	return verr.Error()
}

type Aside struct {
	Path string
	Why  string
}

func Keep(path string, valid Valid, perm fs.FileMode, now time.Time) (Aside, error) {
	b, err := os.ReadFile(path) //nolint:gosec
	if errors.Is(err, fs.ErrNotExist) {
		return Aside{}, nil
	}
	if err != nil {
		return Aside{}, fmt.Errorf("read: %w", err)
	}
	if verr := valid(b); verr != nil {
		return keepBad(path, b, verr, now)
	}

	if old, err := os.ReadFile(Bak(path)); err == nil && bytes.Equal(old, b) {
		return Aside{}, nil
	}
	return Aside{}, WriteFile(Bak(path), b, perm)
}

func keepBad(path string, b []byte, verr error, now time.Time) (Aside, error) {
	kept, err := keptAlready(path, b)
	if err != nil {
		return Aside{}, err
	}
	if kept {
		return Aside{}, nil
	}
	stamp := path + ".bad-" + now.Format("20060102-150405")
	for i := 1; i < 1000; i++ {
		name := stamp
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}

		if _, err := os.Lstat(name); err == nil {
			continue
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return Aside{}, fmt.Errorf("keep %s aside: %w", path, err)
		}
		_, err = f.Write(b)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			if rerr := os.Remove(name); rerr != nil {
				err = errors.Join(err, rerr)
			}
			return Aside{}, fmt.Errorf("keep %s aside as %s: %w", path, name, err)
		}
		return Aside{Path: name, Why: describe(b, verr)}, nil
	}
	return Aside{}, fmt.Errorf("keep %s aside: no free name", path)
}

func keptAlready(path string, b []byte) (bool, error) {
	names, err := filepath.Glob(globEscape(path) + ".bad-*")
	if err != nil {
		return false, fmt.Errorf("look for copies of %s: %w", path, err)
	}
	for _, name := range names {
		if fi, err := os.Stat(name); err != nil || fi.Size() != int64(len(b)) {
			continue
		}
		if old, err := os.ReadFile(name); err == nil && bytes.Equal(old, b) { //nolint:gosec
			return true, nil
		}
	}
	return false, nil
}

func globEscape(s string) string {
	if runtime.GOOS == "windows" {
		return strings.NewReplacer("[", "[[]", "*", "[*]", "?", "[?]").Replace(s)
	}
	return strings.NewReplacer(`\`, `\\`, "[", `\[`, "*", `\*`, "?", `\?`).Replace(s)
}
