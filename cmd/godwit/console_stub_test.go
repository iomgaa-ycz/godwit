//go:build !console

package main

import (
	"os"
	"strings"
	"testing"
)

func TestStubBuildServesThePlaceholderOverRealHTTP(t *testing.T) {
	b, err := os.ReadFile("../../web/placeholder/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !consoleStub || !strings.Contains(string(b), "本构建未包含前端") {
		t.Fatal("the default build is not the stub build")
	}
	checkConsoleWiring(t, string(b))
}

func TestStubBuildWithAdminOff(t *testing.T) { checkAdminDisabled(t) }

func TestStubBuildTransportAndProxyNotice(t *testing.T) { checkRemoteTransportAndProxyLog(t) }
