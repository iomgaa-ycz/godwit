package chat_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

const aliased = "glm-5.3-flash-upstream"

func aliasWorld(t *testing.T, u *upstream) *world {
	t.Helper()
	dir := t.TempDir()
	accounts := filepath.Join(dir, config.AccountsDir)
	if err := os.Mkdir(accounts, 0o750); err != nil {
		t.Fatal(err)
	}
	file := `{"adapter":"` + openaicompat.Name + `","models":[{"name":"` + aliased + `","alias":"` + model + `"}],` +
		`"credential":"` + upKey + `","settings":{"base_url":"` + u.base() + `"}}`
	if err := os.WriteFile(filepath.Join(accounts, "a1.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	accts, _, err := config.LoadAccounts(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return worldOn(t, u, options{accounts: accts})
}

func sentModel(t *testing.T, u *upstream) string {
	t.Helper()
	if u.count() != 1 {
		t.Fatalf("the upstream got %d requests, want 1", u.count())
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(u.body(0), &req); err != nil {
		t.Fatal(err)
	}
	return req.Model
}

func TestAliasNonStream(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	sent := strings.Replace(string(sample), `"model":"`+model+`"`, `"model":"`+aliased+`"`, 1)
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { jsonReply(w, http.StatusOK, sent) })
	w := aliasWorld(t, u)
	r := w.call(request(false, ""))
	if r.status != http.StatusOK || string(r.body) != sent {
		t.Fatalf("status %d, body %q; want 200 and the upstream body, which names %s", r.status, r.body, aliased)
	}
	if got := sentModel(t, u); got != aliased {
		t.Errorf("the upstream was sent the model %q, want its own name %q", got, aliased)
	}
	w.wantFailures()
}

func TestAliasStream(t *testing.T) {
	all, usageFrame := openAIFrames(t)
	sent := make([]string, len(all))
	for i, f := range all {
		sent[i] = strings.ReplaceAll(f, `"model":"`+model+`"`, `"model":"`+aliased+`"`)
	}
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
	w := aliasWorld(t, u)
	r := w.call(request(true, ""))
	want := strings.Replace(strings.Join(sent, ""), strings.ReplaceAll(usageFrame, `"model":"`+model+`"`, `"model":"`+aliased+`"`), "", 1)
	if r.status != http.StatusOK || string(r.body) != want {
		t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
	}
	if got := sentModel(t, u); got != aliased {
		t.Errorf("the upstream was sent the model %q, want its own name %q", got, aliased)
	}
	w.wantFailures()
}
