package filekit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func ResolveDir(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("the path is empty")
	}
	if strings.HasPrefix(dir, "~") {
		remainder := strings.TrimPrefix(dir, "~")
		if remainder != "" && remainder[0] != '/' && remainder[0] != '\\' {
			return "", fmt.Errorf("%q: \"~user\" is not supported; write \"~/...\" for the home directory or an absolute path", dir)
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve %q: %w", dir, err)
		}

		remainder = strings.TrimLeft(remainder, `/\`)
		dir = filepath.Clean(filepath.Join(home, filepath.FromSlash(strings.ReplaceAll(remainder, `\`, "/"))))
	} else {
		dir = filepath.Clean(dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("make %q absolute: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("%w; Godwit does not create it", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", abs)
	}
	return abs, nil
}

func CanonicalDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("make %q absolute: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve the symbolic links of %q: %w", abs, err)
	}
	return resolved, nil
}
