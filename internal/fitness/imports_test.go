package fitness

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func kernelPluginImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./internal/kernel/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(_, dep string) bool {
		return strings.HasPrefix(dep, mod+"/plugins/")
	}), nil
}

func pluginKey(mod, importPath string) (string, bool) {
	rel, ok := strings.CutPrefix(importPath, mod+"/plugins/")
	if !ok {
		return "", false
	}
	parts := strings.SplitN(rel, "/", 3)
	return strings.Join(parts[:min(len(parts), 2)], "/"), true
}

func pluginCrossImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./plugins/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(owner, dep string) bool {
		own, ok := pluginKey(mod, owner)
		if !ok || own == "all" || strings.HasPrefix(own, "all/") {
			return false
		}
		other, ok := pluginKey(mod, dep)
		return ok && other != own
	}), nil
}

func TestKernelDoesNotImportPlugins(t *testing.T) {
	t.Parallel()
	bad, err := kernelPluginImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: the kernel never imports a plugin", b)
	}
}

func TestPluginsDoNotImportEachOther(t *testing.T) {
	t.Parallel()
	bad, err := pluginCrossImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: a plugin never imports another", b)
	}
}

func TestKernelImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := kernelPluginImports(t.Context(), "testdata/kernelimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/kernelimports/internal/kernel (tests) depends on example.com/kernelimports/plugins/upstream/testonly",
		"example.com/kernelimports/internal/kernel depends on example.com/kernelimports/plugins/upstream/fake",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}

func TestPluginImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := pluginCrossImports(t.Context(), "testdata/pluginimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/pluginimports/plugins/ingress/beta (tests) depends on example.com/pluginimports/plugins/upstream/alpha",
		"example.com/pluginimports/plugins/ingress/beta (tests) depends on example.com/pluginimports/plugins/upstream/alpha/wire",
		"example.com/pluginimports/plugins/upstream/alpha depends on example.com/pluginimports/plugins/ingress/beta",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}

func kernelIRImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./internal/kernel/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(_, dep string) bool {
		return strings.HasPrefix(dep, mod+"/internal/ir/")
	}), nil
}

func irKey(mod, importPath string) (string, bool) {
	rel, ok := strings.CutPrefix(importPath, mod+"/internal/ir/")
	if !ok {
		return "", false
	}
	kind, _, _ := strings.Cut(rel, "/")
	return kind, true
}

func irOutwardImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./internal/ir/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(owner, dep string) bool {
		own, ok := irKey(mod, owner)
		if !ok || (dep != mod && !strings.HasPrefix(dep, mod+"/")) {
			return false
		}
		other, ok := irKey(mod, dep)
		return !ok || other != own
	}), nil
}

func TestKernelDoesNotImportIR(t *testing.T) {
	t.Parallel()
	bad, err := kernelIRImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: the kernel never imports an intermediate representation", b)
	}
}

func TestIRImportsOnlyItself(t *testing.T) {
	t.Parallel()
	bad, err := irOutwardImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: an intermediate representation imports only its own kind", b)
	}
}

func TestIRCheckCoversChat(t *testing.T) {
	t.Parallel()
	mod, err := modulePath(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := listDeps(t.Context(), repoRoot, "./internal/ir/...")
	if err != nil {
		t.Fatal(err)
	}
	want := mod + "/internal/ir/chat"
	for _, p := range pkgs {
		if p.ImportPath == want {
			return
		}
	}
	t.Errorf("go list ./internal/ir/... did not list %s", want)
}

func TestKernelIRImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := kernelIRImports(t.Context(), "testdata/irimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/irimports/internal/kernel (tests) depends on example.com/irimports/internal/ir/beta",
		"example.com/irimports/internal/kernel depends on example.com/irimports/internal/ir/gamma",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}

func TestIRImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := irOutwardImports(t.Context(), "testdata/irimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/irimports/internal/ir/alpha depends on example.com/irimports/internal/kernel/contract",
		"example.com/irimports/internal/ir/alpha depends on example.com/irimports/plugins/upstream/fake",
		"example.com/irimports/internal/ir/beta (tests) depends on example.com/irimports/internal/ir/gamma",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}

func kernelKitImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./internal/kernel/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(_, dep string) bool {
		return strings.HasPrefix(dep, mod+"/internal/upstreamkit/")
	}), nil
}

func TestKernelDoesNotImportUpstreamKit(t *testing.T) {
	t.Parallel()
	bad, err := kernelKitImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: the kernel never imports a shared upstream package", b)
	}
}

func TestKernelKitImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := kernelKitImports(t.Context(), "testdata/kitimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/kitimports/internal/kernel (tests) depends on example.com/kitimports/internal/upstreamkit/beta",
		"example.com/kitimports/internal/kernel depends on example.com/kitimports/internal/upstreamkit/alpha",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}

func kernelIngressKitImports(ctx context.Context, root string) ([]string, error) {
	mod, err := modulePath(ctx, root)
	if err != nil {
		return nil, err
	}
	pkgs, err := listDeps(ctx, root, "./internal/kernel/...")
	if err != nil {
		return nil, err
	}
	return violations(pkgs, func(_, dep string) bool {
		return strings.HasPrefix(dep, mod+"/internal/ingresskit/")
	}), nil
}

func TestKernelDoesNotImportIngressKit(t *testing.T) {
	t.Parallel()
	bad, err := kernelIngressKitImports(t.Context(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Errorf("%s: the kernel never imports a shared inbound package", b)
	}
}

func TestKernelIngressKitImportCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	bad, err := kernelIngressKitImports(t.Context(), "testdata/ingresskitimports")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com/ingresskitimports/internal/kernel (tests) depends on example.com/ingresskitimports/internal/ingresskit/beta",
		"example.com/ingresskitimports/internal/kernel depends on example.com/ingresskitimports/internal/ingresskit/alpha",
	}
	if !slices.Equal(bad, want) {
		t.Errorf("violations = %q, want %q", bad, want)
	}
}
