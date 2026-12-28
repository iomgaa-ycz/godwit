package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodingPlanBadSettingsRefuseStartup(t *testing.T) {
	for _, id := range []string{"openai-compat", "anthropic"} {
		path := "/api/coding/paas/v4"
		if id == "anthropic" {
			path = "/api/anthropic"
		}
		for _, plan := range []string{`""`, `null`, `1`, `"unknown"`} {
			t.Run(id+"/"+plan, func(t *testing.T) {
				addr := freeAddr(t)
				account := fmt.Sprintf(`{"adapter":%q,"models":["test-model"],"credential":%q,"settings":{"base_url":%q,"plan":%s}}`, id, upstreamKey, "https://api.z.ai"+path, plan)
				d := deploy(t, addr, allPlugins+"  - id: anthropic\n", map[string]string{"bad": account})
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				logs := &logBuf{}
				err := run(ctx, d.config, logs.logger(), io.Discard)
				if err == nil || !strings.Contains(err.Error(), "plan") || dials(addr) {
					t.Fatalf("invalid plan did not refuse startup: %v", err)
				}
				if strings.Contains(err.Error(), upstreamKey) || strings.Contains(logs.String(), upstreamKey) {
					t.Fatal("startup error leaked credential")
				}
			})
		}
	}
}

func TestCodingPlanBadReloadKeepsServingOldAccount(t *testing.T) {
	for _, id := range []string{"openai-compat", "anthropic"} {
		t.Run(id, func(t *testing.T) {
			u, auths := upstream(t, nil)
			d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: anthropic\n", map[string]string{"a": accountFile(u.URL)})
			r := start(t, d.config)
			addr := r.started(t)

			bad := fmt.Sprintf(`{"adapter":%q,"models":["different-model"],"credential":"new-local-key","settings":{"base_url":"https://api.z.ai/api/paas/v4","plan":"glm-coding"}}`, id)
			atomicWrite(t, filepath.Join(d.accounts, "a.json"), bad)
			eventually(t, r, "bad coding path refused", func() bool { return len(r.records("ERROR", "account file refused")) == 1 })
			if r.reloads() != 0 {
				t.Fatal("bad reload was partly accepted")
			}
			if status, _, err := postChat(addr); err != nil || status != http.StatusOK {
				t.Fatalf("old configuration stopped serving: %d %v", status, err)
			}
			if got := <-auths; got != "Bearer "+upstreamKey {
				t.Fatalf("old credential was replaced: %s", got)
			}
			if err := r.stop(t, 3*time.Second); err != nil {
				t.Fatal(err)
			}
		})
	}
}
