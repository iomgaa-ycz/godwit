//go:build console

package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestConsoleBuildServesTheEmbeddedFrontendOverRealHTTP(t *testing.T) {
	if consoleStub {
		t.Fatal("the console build is flagged as the stub")
	}
	index, err := os.ReadFile("../../web/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	checkConsoleWiring(t, string(index))
	refs := regexp.MustCompile(`/admin/assets/[A-Za-z0-9._-]+\.(js|css)`).FindAllString(string(index), -1)
	if len(refs) == 0 {
		t.Fatal("the embedded index references no hashed asset")
	}
	s := serveAdmin(t, "")
	for _, ref := range refs {
		disk, err := os.ReadFile("../../web/dist/" + strings.TrimPrefix(ref, "/admin/")) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		a := s.fetch(t, "GET", ref, nil)
		want := "text/javascript; charset=utf-8"
		if strings.HasSuffix(ref, ".css") {
			want = "text/css; charset=utf-8"
		}
		if a.status != 200 || a.body != string(disk) || a.header.Get("Content-Type") != want || a.header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("%s: %d %q %q", ref, a.status, a.header.Get("Content-Type"), a.header.Get("Cache-Control"))
		}
		if h := s.fetch(t, "HEAD", ref, nil); h.status != 200 || h.body != "" {
			t.Fatalf("HEAD %s: %d", ref, h.status)
		}
		if m := s.fetch(t, "GET", ref+".map", nil); m.status != 404 {
			t.Fatalf("%s.map: %d", ref, m.status)
		}
	}
	if a := s.fetch(t, "GET", "/admin/index.html", nil); a.header.Get("Cache-Control") != "no-cache" {
		t.Fatal("index is cacheable")
	}
}

func TestConsoleBuildWithAdminOff(t *testing.T) { checkAdminDisabled(t) }

func TestConsoleBuildTransportAndProxyNotice(t *testing.T) { checkRemoteTransportAndProxyLog(t) }
