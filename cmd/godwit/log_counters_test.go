package main

import (
	"crypto/rand"
	"log/slog"
	"testing"

	"github.com/tidwall/gjson"
)

func TestSampledLogLinesShowInTheAdminCounters(t *testing.T) {
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})
	key := rand.Text() + rand.Text()
	t.Setenv("GODWIT_TEST_START_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_START_ADMIN\n")
	r := startCLI(t, d.config)
	s := adminServer{addr: r.started(t), key: key, run: r}
	for range 25 {
		slog.Info("a probe line said more often than the log keeps")
	}
	a := s.fetch(t, "GET", "/admin/v1/counters", s.bearer)
	var sampled int64
	for _, c := range gjson.Get(a.body, "counters").Array() {
		if c.Get("slot").Str == "log" && c.Get("event").Str == "lines_sampled" {
			sampled = c.Get("count").Int()
		}
	}
	if a.status != 200 || sampled != 15 {
		t.Fatalf("counters %d %s: lines_sampled %d, want 15", a.status, a.body, sampled)
	}
}
