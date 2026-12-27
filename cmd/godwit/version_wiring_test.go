package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

func TestVersionWiring(t *testing.T) {
	original := buildinfo.Version
	t.Cleanup(func() {
		buildinfo.Version = original
		version = "dev"
	})
	buildinfo.Version = "dev"
	if got := httpsend.UserAgent(); got != "godwit/dev" {
		t.Fatalf("unwired UserAgent = %q, want godwit/dev", got)
	}
	version = "0.0.0-test"
	wireVersion()
	if buildinfo.Version != "0.0.0-test" {
		t.Fatalf("buildinfo.Version = %q, want 0.0.0-test", buildinfo.Version)
	}
	if got := httpsend.UserAgent(); got != "godwit/0.0.0-test" {
		t.Fatalf("wired UserAgent = %q, want godwit/0.0.0-test", got)
	}
	var stdout, stderr bytes.Buffer
	if code := cli(context.Background(), []string{"version"}, &stdout, &stderr); code != 0 || stdout.String() != "godwit 0.0.0-test\n" {
		t.Fatalf("version gave %d and %q", code, stdout.String())
	}
}
