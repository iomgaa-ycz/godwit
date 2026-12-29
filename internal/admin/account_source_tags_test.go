package admin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
)

func TestSourceTagWrites(t *testing.T) {
	for _, tc := range []struct {
		name, action, mode, body string
		message                  string
		want                     []string
	}{
		{"create", "create", "success", createStreamWaitBody(`"source_tags":["standard","eu"]`), "", []string{"standard", "eu"}},
		{"create without tags", "create", "success", createStreamWaitBody(`"source_tags":[]`), "", nil},
		{"update", "update", "merge", updateStreamWaitBody(`"source_tags":["vip"]`), "", []string{"vip"}},
		{"update with null", "update", "merge", updateStreamWaitBody(`"source_tags":null`), "", nil},
		{"create with a bad tag", "create", "success", createStreamWaitBody(`"source_tags":["VIP"]`), "source_tags: invalid", nil},
		{"update with a repeated tag", "update", "merge", updateStreamWaitBody(`"source_tags":["vip","vip"]`), "source_tags: invalid", nil},
		{"create a tagged template", "create", "success", `{"account":"a","definition":{"adapter":"up","template":true,"models":["m"],"source_tags":["vip"]}}`, "source_tags: forbidden for template", nil},
		{"tag a template", "update", "template", updateStreamWaitBody(`"source_tags":["vip"]`), "source_tags: forbidden for template", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, tc.action, tc.mode)
			if tc.message != "" {
				wantInvalidAccount(t, h, key, tc.action, tc.body, tc.message, f)
				raw, err := os.ReadFile(f.path)
				if tc.action == "create" && !errors.Is(err, os.ErrNotExist) || tc.action == "update" && string(raw) != string(f.before) {
					t.Fatalf("the refused write left %q, %v", raw, err)
				}
				return
			}
			if w := request(t, h, key, "POST", "/admin/v1/accounts/"+tc.action, tc.body, nil); w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			_, raw := writtenAccount(t, f)
			got, err := config.ParseAccountBytes("a", raw)
			if err != nil || !slices.Equal(got.SourceTags, tc.want) {
				t.Fatalf("stored tags %q (%v), want %q", got.SourceTags, err, tc.want)
			}
		})
	}
}

func TestAccountDetailShowsSourceTags(t *testing.T) {
	h, key, files := detailFixture(t, "detail_current")
	const content = `{"adapter":"up","models":["m"],"source_tags":["standard"]}`
	if err := os.WriteFile(filepath.Join(h.writes.DataDir, "accounts", "a.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	files.hashes["a"] = fileHash(content)
	w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	var answer struct {
		File struct {
			SourceTags []string `json:"source_tags"`
		} `json:"file"`
		FileStatus string `json:"file_status"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || answer.FileStatus != "current" || !slices.Equal(answer.File.SourceTags, []string{"standard"}) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
