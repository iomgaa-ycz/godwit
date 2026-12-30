package budgets

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	ID = "budgets"

	writeErrorDegrade = "degrade"
	writeErrorDeny    = "deny"

	defaultRetentionDays = 90
	leastRetentionDays   = 32
)

type config struct {
	dir           string
	location      *time.Location
	retentionDays int
	unpriced      string
	onWriteError  string
	weights       budgetsapi.TokenWeights
	rules         []budgetsapi.Rule
}

type writtenConfig struct {
	Dir           *string        `json:"dir"`
	MemoryOnly    bool           `json:"memory_only"`
	Timezone      *string        `json:"timezone"`
	RetentionDays int32          `json:"retention_days"`
	Unpriced      string         `json:"unpriced"`
	OnWriteError  string         `json:"on_write_error"`
	TokenWeights  jsontext.Value `json:"token_weights"`
	Rules         []writtenRule  `json:"rules"`
}

type writtenRule struct {
	ID           string         `json:"id"`
	Project      *string        `json:"project"`
	KeyID        *string        `json:"key_id"`
	ModelPattern *string        `json:"model_pattern"`
	Metric       string         `json:"metric"`
	Cap          jsontext.Value `json:"cap"`
	Cycle        string         `json:"cycle"`
	CycleHours   *int           `json:"cycle_hours"`
	Enforce      *bool          `json:"enforce"`
	Note         string         `json:"note"`
}

var nullOnlyWhereOptional = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, into any) error {
	switch into.(type) {
	case **string, **int:
		return errors.ErrUnsupported
	}
	if dec.PeekKind() == 'n' {
		return errors.New("null is not a value here; write one or leave the key out")
	}
	return errors.ErrUnsupported
}))

func init() {
	contract.Register(contract.Manifest{
		ID: ID, Slots: []string{"meter"}, Builtin: true,
		Requires: []string{budgetsapi.ServiceHost, pricingapi.ServiceCosts}, Provides: []string{budgetsapi.ServiceState},
		Apply: apply,
	})
}

func parseConfig(raw json.RawMessage) (*config, error) {
	written := writtenConfig{RetentionDays: defaultRetentionDays, Unpriced: budgetsapi.UnpricedDeny, OnWriteError: writeErrorDegrade}
	if err := jsonv2.Unmarshal(raw, &written, jsonv2.RejectUnknownMembers(true), nullOnlyWhereOptional); err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	switch {
	case (written.Dir != nil) == written.MemoryOnly:
		return nil, fmt.Errorf("%s: write exactly one of dir and memory_only: true", ID)
	case written.RetentionDays < leastRetentionDays:
		return nil, fmt.Errorf("%s.retention_days must be at least %d", ID, leastRetentionDays)
	case written.Unpriced != budgetsapi.UnpricedDeny && written.Unpriced != budgetsapi.UnpricedAllow:
		return nil, fmt.Errorf("%s.unpriced must be %s or %s", ID, budgetsapi.UnpricedDeny, budgetsapi.UnpricedAllow)
	case written.OnWriteError != writeErrorDegrade && written.OnWriteError != writeErrorDeny:
		return nil, fmt.Errorf("%s.on_write_error must be %s or %s", ID, writeErrorDegrade, writeErrorDeny)
	}
	c := &config{
		location: time.Local, retentionDays: int(written.RetentionDays), unpriced: written.Unpriced, onWriteError: written.OnWriteError,
		weights: budgetsapi.DefaultTokenWeights(),
	}
	var err error
	if written.Timezone != nil {
		if c.location, err = loadLocation(*written.Timezone); err != nil {
			return nil, err
		}
	}
	if written.TokenWeights != nil {
		if c.weights, err = budgetsapi.ParseTokenWeights(written.TokenWeights); err != nil {
			return nil, fmt.Errorf("%s: %w", ID, err)
		}
	}
	if c.rules, err = parseRules(written.Rules); err != nil {
		return nil, err
	}
	if written.Dir != nil {
		if c.dir, err = filekit.ResolveDir(*written.Dir); err == nil {
			c.dir, err = filekit.CanonicalDir(c.dir)
		}
		if err != nil {
			return nil, fmt.Errorf("%s.dir: %w", ID, err)
		}
	}
	return c, nil
}

func loadLocation(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, fmt.Errorf("%s.timezone must be an IANA time zone name such as Asia/Shanghai; leave it out for the zone of the server", ID)
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%s.timezone: %w", ID, err)
	}
	return location, nil
}

func parseRules(written []writtenRule) ([]budgetsapi.Rule, error) {
	if len(written) > budgetsapi.MaxConfigRules {
		return nil, fmt.Errorf("%s.rules has %d budgets; at most %d are allowed", ID, len(written), budgetsapi.MaxConfigRules)
	}
	seen := make(map[string]bool, len(written))
	rules := make([]budgetsapi.Rule, 0, len(written))
	for i, w := range written {
		rule, err := w.rule()
		if err == nil && seen[rule.ID] {
			err = errors.New("the id is written twice")
		}
		if err != nil {
			return nil, fmt.Errorf("%s.rules[%d] %q: %w", ID, i, w.ID, err)
		}
		seen[rule.ID] = true
		rules = append(rules, rule)
	}
	return rules, nil
}

func (w writtenRule) rule() (budgetsapi.Rule, error) {
	if err := budgetsapi.CheckConfigID(w.ID); err != nil {
		return budgetsapi.Rule{}, fmt.Errorf("check the id: %w", err)
	}
	out := budgetsapi.Rule{
		ID: w.ID, Origin: budgetsapi.OriginConfig, ManagedBy: budgetsapi.ManagedByAdmin,
		Metric: w.Metric, Cycle: w.Cycle, Enforce: w.Enforce == nil || *w.Enforce, Note: w.Note,
	}
	for _, field := range []struct {
		name  string
		given *string
		into  *string
	}{{"project", w.Project, &out.Project}, {"key_id", w.KeyID, &out.KeyID}, {"model_pattern", w.ModelPattern, &out.ModelPattern}} {
		if field.given == nil {
			continue
		}
		if *field.given == "" {
			return budgetsapi.Rule{}, fmt.Errorf("%s must not be empty; leave it out to match everything", field.name)
		}
		*field.into = *field.given
	}
	if w.CycleHours != nil {
		if *w.CycleHours == 0 {
			return budgetsapi.Rule{}, fmt.Errorf("cycle_hours must be from 1 to %d", budgetsapi.MaxCycleHours)
		}
		out.CycleHours = *w.CycleHours
	}
	if w.Cap == nil {
		return budgetsapi.Rule{}, errors.New("cap is required")
	}
	var capErr error
	out.Cap, capErr = budgetsapi.ParseCap(w.Metric, string(w.Cap))
	out, err := budgetsapi.CheckRule(out)
	if err := errors.Join(err, capErr); err != nil {
		return budgetsapi.Rule{}, fmt.Errorf("check the budget: %w", err)
	}
	return out, nil
}

type instance struct {
	config *config
	host   budgetsapi.Host
	costs  pricingapi.Costs
}

var (
	_ contract.Meter   = (*instance)(nil)
	_ budgetsapi.State = (*instance)(nil)
)

func (p *instance) Reserve(context.Context, *contract.Call) error { return nil }

func (p *instance) Record(context.Context, *contract.Call, *contract.Attempt, contract.Usage) error {
	return nil
}

func (p *instance) Settle(context.Context, *contract.Call, contract.Settlement) error { return nil }

func (p *instance) Refund(context.Context, *contract.Call) error { return nil }

func (p *instance) View() budgetsapi.View {
	storage := budgetsapi.StorageMemory
	if p.config.dir != "" {
		storage = budgetsapi.StorageFile
	}
	return budgetsapi.View{
		Timezone: p.config.location.String(), Unpriced: p.config.unpriced, Weights: p.config.weights,
		CountLog: budgetsapi.CountLog{Storage: storage},
	}
}

func (p *instance) ConfigRules() []budgetsapi.Rule { return slices.Clone(p.config.rules) }

func (p *instance) Dir() string { return p.config.dir }

func (p *instance) DirCurrency() string { return "" }

func apply(ctx contract.Ctx) error {
	c, err := parseConfig(ctx.Config())
	if err != nil {
		return err
	}
	p := &instance{config: c}
	service, _ := ctx.Service(budgetsapi.ServiceHost)
	if p.host, _ = service.(budgetsapi.Host); p.host == nil {
		return fmt.Errorf("%s: the host service %s gives no budgets host", ID, budgetsapi.ServiceHost)
	}
	service, _ = ctx.Service(pricingapi.ServiceCosts)
	if p.costs, _ = service.(pricingapi.Costs); p.costs == nil {
		return fmt.Errorf("%s: the host service %s gives no costs", ID, pricingapi.ServiceCosts)
	}
	if err := ctx.Provide(budgetsapi.ServiceState, p); err != nil {
		return fmt.Errorf("%s: provide the state: %w", ID, err)
	}
	if _, err := ctx.Registry().Meter(ID, p); err != nil {
		return fmt.Errorf("%s: register the meter: %w", ID, err)
	}
	return nil
}
