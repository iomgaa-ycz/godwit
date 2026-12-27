package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	eventsProbeID     = "events-config-probe"
	eventsProbeConfig = "    config:\n      kind: probe\n      list: [a, b]\n"
	eventsAdmin       = "admin:\n  secret_env: GODWIT_TEST_EVENTS_ADMIN\n"
)

var (
	eventsProbeApplies atomic.Int64
	eventsProbeBytes   atomic.Pointer[[]byte]
)

func init() {
	contract.Register(contract.Manifest{ID: eventsProbeID, Slots: []string{}, Apply: func(c contract.Ctx) error {
		cfg := bytes.Clone(c.Config())
		eventsProbeBytes.Store(&cfg)
		eventsProbeApplies.Add(1)
		return nil
	}})
}

func rawEvents(body string) string {
	return gjson.Get(body, "events").Raw
}

func eventsServer(t *testing.T, plugins, tail string) (adminServer, deployment) {
	t.Helper()
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins+plugins, map[string]string{"a": accountFile(up.URL)})
	key := rand.Text() + rand.Text()
	t.Setenv("GODWIT_TEST_EVENTS_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+eventsAdmin+tail)
	r := start(t, d.config)
	return adminServer{addr: r.started(t), key: key, run: r}, d
}

func TestRunServesTheConfiguredEvents(t *testing.T) {
	s, _ := eventsServer(t, "", "events:\n  slow_first_token:\n    enabled: false\n    threshold: 90s\n  merge_gap: 0\n  running: false\n  budget:\n    records: 12345\n")
	a := s.fetch(t, "GET", "/admin/v1/config", s.bearer)
	if a.status != 200 {
		t.Fatalf("config: %d %s", a.status, a.body)
	}
	want := `{"slow_first_token":{"enabled":false,"threshold":"1m30s"},"merge_gap":"0s","running":false,` +
		`"budget":{"records":12345,"fragments":500000,"associations":1000000,"summaries":2000000,"inflight":50000,` +
		`"detail_items":20000000,"edges":50000000,"hits":5000000,"groups":200000,"output_bytes":8388608}}`
	if got := rawEvents(a.body); got != want {
		t.Fatalf("events\n got %s\nwant %s", got, want)
	}
}

func TestRunRefusesInvalidEventsBeforeListening(t *testing.T) {
	for _, tc := range []struct {
		name, events string
		line         int
	}{
		{"unknown_key", "events:\n  " + loadMarker + ": 1\n", 2},
		{"negative_gap", "events:\n  merge_gap: -1s\n", 2},
		{"null_budget", "events:\n  budget: null\n", 2},
		{"null_tag", "events: !!null {}\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := taken.Close(); err != nil {
					t.Error(err)
				}
			}()
			d := deploy(t, taken.Addr().String(), allPlugins, nil)
			before := strings.Count(readFile(t, d.config), "\n")
			write(t, d.config, readFile(t, d.config)+tc.events)
			want := fmt.Sprintf("load configuration %s: events is invalid (line %d)", d.config, before+tc.line)
			requireStartupFailure(t, d.config, want, 1, false)
		})
	}
}

func TestEventsReloadDoesNotApplyPluginsAgain(t *testing.T) {
	probe := "  - id: " + eventsProbeID + "\n" + eventsProbeConfig
	before := eventsProbeApplies.Load()
	s, d := eventsServer(t, probe, "events:\n  merge_gap: 5m\n")
	if got := eventsProbeApplies.Load() - before; got != 1 {
		t.Fatalf("the probe was applied %d times at start", got)
	}
	started := eventsProbeBytes.Load()
	seen := len(s.run.records("INFO", "configuration reloaded"))
	atomicWrite(t, d.config, strings.Replace(readFile(t, d.config), "merge_gap: 5m", "merge_gap: 0", 1))
	if a := s.fetch(t, "POST", "/admin/v1/reload", s.bearer); a.status != 200 || strings.Contains(a.body, `"result":"invalid"`) || strings.Contains(a.body, `"result":"refused"`) {
		t.Fatalf("reload: %d %s", a.status, a.body)
	}
	eventually(t, s.run, "the new events are served", func() bool {
		return strings.Contains(rawEvents(s.fetch(t, "GET", "/admin/v1/config", s.bearer).body), `"merge_gap":"0s"`)
	})
	var changes []string
	for _, rec := range s.run.records("INFO", "configuration reloaded")[seen:] {
		changes = append(changes, rec.Get("msg").Str+"|"+rec.Get("change").Str)
	}
	if len(changes) != 1 || changes[0] != "configuration reloaded|configuration" {
		t.Fatalf("reloads %v, want exactly one configuration reloaded of change configuration", changes)
	}
	if got := eventsProbeApplies.Load() - before; got != 1 {
		t.Fatalf("the probe was applied %d times after the reload", got)
	}
	cfg, err := config.Load(d.config)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range cfg.Plugins {
		if p.ID == eventsProbeID {
			found = true
			if !bytes.Equal(p.Config, *started) {
				t.Fatalf("the probe bytes %s differ from the reloaded file's %s", *started, p.Config)
			}
		}
	}
	if !found {
		t.Fatal("the reloaded file has no probe entry")
	}
}
