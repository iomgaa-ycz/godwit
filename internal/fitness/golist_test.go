package fitness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

const repoRoot = "../.."

type goPackage struct {
	ImportPath string
	Name       string
	ForTest    string
	Deps       []string
	DepOnly    bool
}

func (p goPackage) owner() (string, bool) {
	if p.ForTest != "" {
		return p.ForTest, true
	}
	if base, ok := strings.CutSuffix(p.ImportPath, ".test"); ok && p.Name == "main" {
		return base, true
	}
	return p.ImportPath, false
}

func depPath(dep string) string {
	base, variant, ok := strings.Cut(dep, " [")
	if !ok {
		return dep
	}
	if under, ok := strings.CutSuffix(strings.TrimSuffix(variant, "]"), ".test"); ok && base == under+"_test" {
		return under
	}
	return base
}

func violations(pkgs []goPackage, bad func(owner, dep string) bool) []string {
	seen := map[[2]string]bool{}
	var lines []string

	for _, wantTest := range []bool{false, true} {
		for _, p := range pkgs {
			own, test := p.owner()
			if test != wantTest {
				continue
			}
			for _, raw := range p.Deps {
				d := depPath(raw)
				key := [2]string{own, d}
				if seen[key] || !bad(own, d) {
					continue
				}
				seen[key] = true
				label := own
				if test {
					label += " (tests)"
				}
				lines = append(lines, label+" depends on "+d)
			}
		}
	}
	slices.Sort(lines)
	return lines
}

func goCommand(ctx context.Context, root string, args ...string) ([]byte, error) {
	//nolint:gosec
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s in %s: %w\n%s", strings.Join(args, " "), root, err, stderr.String())
	}
	return out, nil
}

func modulePath(ctx context.Context, root string) (string, error) {
	out, err := goCommand(ctx, root, "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func listDeps(ctx context.Context, root, pattern string) ([]goPackage, error) {
	out, err := goCommand(ctx, root, "list", "-deps", "-test", "-json", pattern)
	if err != nil {
		return nil, err
	}
	var matched []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list output in %s: %w", root, err)
		}
		if !p.DepOnly {
			matched = append(matched, p)
		}
	}
	if len(matched) == 0 {
		return nil, fmt.Errorf("go list %s in %s matched no packages", pattern, root)
	}
	return matched, nil
}
