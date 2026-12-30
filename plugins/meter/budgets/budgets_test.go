package budgets

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func TestEveryKeyOfTheConfigurationIsRead(t *testing.T) {
	dir := t.TempDir()
	c, err := parseConfig(fmt.Appendf(nil, `{"dir": %q, "timezone": "Asia/Shanghai", "retention_days": 32, "unpriced": "allow", "on_write_error": "deny",
		"token_weights": {"output": 4, "cache_read": 0}, "rules": [
		{"id": "all-monthly-spend", "metric": "list_cost", "cap": 500.25, "cycle": "month", "enforce": false, "note": "made up"},
		{"id": "paper-hours", "project": "paper", "key_id": null, "metric": "tokens", "cap": 200000000, "cycle": "hours", "cycle_hours": 5},
		{"id": "agent-opus-daily", "key_id": "agent-ci", "model_pattern": " claude-opus-* ", "metric": "requests", "cap": 0, "cycle": "day", "cycle_hours": null}]}`, dir))
	if err != nil {
		t.Fatal(err)
	}
	rule := budgetsapi.Rule{Origin: "config", ManagedBy: "admin", Enforce: true}
	spend, paper, agent := rule, rule, rule
	spend.ID, spend.Metric, spend.Cap, spend.Cycle, spend.Enforce, spend.Note = "all-monthly-spend", "list_cost", 500_250_000, "month", false, "made up"
	paper.ID, paper.Project, paper.Metric, paper.Cap, paper.Cycle, paper.CycleHours = "paper-hours", "paper", "tokens", 200_000_000, "hours", 5
	agent.ID, agent.KeyID, agent.ModelPattern, agent.Metric, agent.Cycle = "agent-opus-daily", "agent-ci", "claude-opus-*", "requests", "day"
	if want := []budgetsapi.Rule{spend, paper, agent}; !reflect.DeepEqual(c.rules, want) {
		t.Errorf("rules = %+v\nwant %+v", c.rules, want)
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	weights := budgetsapi.TokenWeights{Input: 1000, Output: 4000, CacheRead: 0, CacheWrite: 1250, CacheWrite1h: 2000}
	if c.dir != canonical || c.location.String() != "Asia/Shanghai" || c.retentionDays != 32 || c.unpriced != "allow" || c.onWriteError != "deny" || c.weights != weights {
		t.Errorf("configuration = %+v", c)
	}
	c, err = parseConfig(budgetstest.Config())
	if err != nil {
		t.Fatal(err)
	}
	if want := (&config{location: time.Local, retentionDays: 90, unpriced: "deny", onWriteError: "degrade", weights: budgetsapi.DefaultTokenWeights(), rules: []budgetsapi.Rule{}}); !reflect.DeepEqual(c, want) {
		t.Errorf("defaults = %+v, want %+v", c, want)
	}
}

func TestTimezoneDoesNotDependOnLocalZone(t *testing.T) {
	t.Setenv("ZONEINFO", "/nonexistent")
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("embedded tzdata did not load Asia/Shanghai: %v", err)
	}
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	for _, local := range []*time.Location{time.UTC, shanghai} {
		time.Local = local
		if _, err := parseConfig(fmt.Appendf(nil, `{"memory_only": true, "timezone": %q}`, local.String())); err != nil {
			t.Errorf("local=%s rejected same-name timezone: %v", local, err)
		}
		if _, err := parseConfig(json.RawMessage(`{"memory_only": true, "timezone": "Local"}`)); err == nil || !strings.Contains(err.Error(), "IANA") {
			t.Errorf("local=%s accepted Local timezone: %v", local, err)
		}
	}
}

func TestGatewayBinaryEmbedsTZData(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-f", `{{range .Deps}}{{.}}{{"\n"}}{{end}}`, "github.com/iomgaa-ycz/godwit/cmd/godwit").CombinedOutput()
	if err != nil {
		t.Fatalf("go list cmd/godwit: %v\n%s", err, out)
	}
	if !slices.Contains(strings.Split(strings.TrimSpace(string(out)), "\n"), "time/tzdata") {
		t.Fatal("cmd/godwit does not embed time/tzdata")
	}
}

func TestAWrongConfigurationIsRefusedWithItsPlace(t *testing.T) {
	const memory = `"memory_only": true, `
	rules := func(parts ...string) string { return memory + `"rules": [{` + strings.Join(parts, `}, {`) + `}]` }
	const tail = `"metric": "tokens", "cap": 1, "cycle": "day"`
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf(`"id": "r%d", `, i) + tail
	}
	if _, err := parseConfig(json.RawMessage(`{` + rules(many[:500]...) + `}`)); err != nil {
		t.Errorf("500 budgets: %v", err)
	}
	for name, tc := range map[string]struct{ raw, want string }{
		"no storage":         {`"retention_days": 90`, "exactly one of dir and memory_only"},
		"both storages":      {memory + `"dir": "/tmp"`, "exactly one of dir and memory_only"},
		"missing directory":  {`"dir": "/nonexistent/budgets"`, "budgets.dir"},
		"unknown key":        {memory + `"currency": "USD"`, "currency"},
		"key twice":          {memory + `"memory_only": true`, "duplicate"},
		"null":               {memory + `"unpriced": null`, "null is not a value"},
		"31 days":            {memory + `"retention_days": 31`, "at least 32"},
		"half a day":         {memory + `"retention_days": 90.5`, "retention_days"},
		"unknown zone":       {memory + `"timezone": "Mars/Olympus"`, "budgets.timezone"},
		"empty zone":         {memory + `"timezone": ""`, "IANA"},
		"zone Local":         {memory + `"timezone": "Local"`, "IANA"},
		"unpriced":           {memory + `"unpriced": "reject"`, "deny or allow"},
		"on_write_error":     {memory + `"on_write_error": "stop"`, "degrade or deny"},
		"weights":            {memory + `"token_weights": {"input": -1}`, "token_weights.input"},
		"null weight":        {memory + `"token_weights": {"input": null}`, "token_weights.input"},
		"501 budgets":        {rules(many...), "at most 500"},
		"no id":              {rules(tail), "budgets.rules[0]"},
		"reserved id":        {rules(`"id": "bud_a", ` + tail), "bud_"},
		"id twice":           {rules(`"id": "a", `+tail, `"id": "a", `+tail), `budgets.rules[1] "a": the id is written twice`},
		"user_id":            {rules(`"id": "a", "user_id": "usr_a", ` + tail), "user_id"},
		"no metric":          {rules(`"id": "a", "cap": 1, "cycle": "day"`), "metric must be"},
		"no cap":             {rules(`"id": "a", "metric": "tokens", "cycle": "day"`), "cap is required"},
		"no cycle":           {rules(`"id": "a", "metric": "tokens", "cap": 1`), "cycle must be"},
		"token fraction":     {rules(`"id": "a", "metric": "tokens", "cap": 1.5, "cycle": "day"`), "cap must have at most 0 decimal places"},
		"seven places":       {rules(`"id": "a", "metric": "list_cost", "cap": 0.0000001, "cycle": "day"`), "6 decimal places"},
		"null enforce":       {rules(`"id": "a", "enforce": null, ` + tail), "null is not a value"},
		"empty project":      {rules(`"id": "a", "project": "", ` + tail), "project must not be empty"},
		"empty pattern":      {rules(`"id": "a", "model_pattern": "", ` + tail), "model_pattern must not be empty"},
		"wrong pattern":      {rules(`"id": "a", "model_pattern": "re:(", ` + tail), "does not compile"},
		"zero hours a day":   {rules(`"id": "a", "cycle_hours": 0, ` + tail), "cycle_hours"},
		"key with a project": {rules(`"id": "a", "project": "p", "key_id": "k", ` + tail), "together"},
	} {
		if _, err := parseConfig(json.RawMessage(`{` + tc.raw + `}`)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, tc.want)
		}
	}
}

func TestTheSkeletonAdmitsEveryCallAndGivesAnEmptyState(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	entries := []pluginrt.Entry{{ID: ID, Config: json.RawMessage(`{"memory_only": true, "timezone": "Asia/Shanghai", "rules": [{"id": "none", "metric": "requests", "cap": 0, "cycle": "total"}]}`)}}
	start := func(services map[string]any) (*pluginrt.Runtime, error) {
		rt, err := pluginrt.NewWithHost(contract.Registered(), hook.NewGuard(log), log, pluginrt.Host{Reads: []string{budgetsapi.ServiceState}, Provides: services})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := rt.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		})
		if err := rt.Reconcile(entries); err != nil {
			return rt, fmt.Errorf("reconcile: %w", err)
		}
		return rt, rt.CheckActive(entries)
	}
	for _, missing := range []string{budgetsapi.ServiceHost, pricingapi.ServiceCosts} {
		services := budgetstest.Services()
		services[missing] = "something else"
		if _, err := start(services); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("a wrong %s: %v", missing, err)
		}
	}
	rt, err := start(budgetstest.Services())
	if err != nil {
		t.Fatal(err)
	}
	set, release := rt.Acquire()
	defer release()
	service, _ := set.Service(budgetsapi.ServiceState)
	state, ok := service.(budgetsapi.State)
	if !ok {
		t.Fatalf("the state is %T", service)
	}
	view := state.View()
	if view.Timezone != "Asia/Shanghai" || view.Unpriced != "deny" || view.Weights != budgetsapi.DefaultTokenWeights() || view.CountLog != (budgetsapi.CountLog{Storage: "memory"}) || len(view.Rules) != 0 {
		t.Errorf("view = %+v", view)
	}
	if rules := state.ConfigRules(); len(rules) != 1 || rules[0].ID != "none" || state.Dir() != "" || state.DirCurrency() != "" {
		t.Errorf("rules = %+v, directory %q, currency %q", rules, state.Dir(), state.DirCurrency())
	}
	for _, m := range set.Meter() {
		if err := m.Impl.Reserve(t.Context(), &contract.Call{ID: "c", Model: "m"}); err != nil {
			t.Errorf("%s refuses a call: %v", m.PluginID, err)
		}
	}
}
