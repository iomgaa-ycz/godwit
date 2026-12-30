package budgetsapi

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	OriginConfig = "config"
	OriginStore  = "store"

	ManagedByAdmin  = "admin"
	ManagedByMember = "member"

	MetricListCost = "list_cost"
	MetricTokens   = "tokens"
	MetricRequests = "requests"

	CycleHours = "hours"
	CycleDay   = "day"
	CycleWeek  = "week"
	CycleMonth = "month"
	CycleTotal = "total"

	StoredIDPrefix = "bud_"

	MaxCap         = 1<<53 - 1
	MaxCycleHours  = 168
	MaxNoteBytes   = 200
	MaxConfigRules = 500
)

var (
	metrics  = []string{MetricListCost, MetricTokens, MetricRequests}
	cycles   = []string{CycleHours, CycleDay, CycleWeek, CycleMonth, CycleTotal}
	configID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

type Rule struct {
	ID           string
	Origin       string
	ManagedBy    string
	Project      string
	UserID       string
	KeyID        string
	ModelPattern string
	Metric       string
	Cap          int64
	CapCurrency  string
	Cycle        string
	CycleHours   int
	Enforce      bool
	Note         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func CheckRule(r Rule) (Rule, error) {
	switch {
	case r.KeyID != "" && (r.Project != "" || r.UserID != ""):
		return Rule{}, errors.New("key_id must not be written together with project or user_id")
	case !slices.Contains(metrics, r.Metric):
		return Rule{}, fmt.Errorf("metric must be one of %s", strings.Join(metrics, ", "))
	case r.Cap < 0 || r.Cap > MaxCap:
		return Rule{}, fmt.Errorf("cap must be from 0 to %d", int64(MaxCap))
	case !slices.Contains(cycles, r.Cycle):
		return Rule{}, fmt.Errorf("cycle must be one of %s", strings.Join(cycles, ", "))
	case r.Cycle == CycleHours && (r.CycleHours < 1 || r.CycleHours > MaxCycleHours):
		return Rule{}, fmt.Errorf("cycle_hours must be from 1 to %d when cycle is %s", MaxCycleHours, CycleHours)
	case r.Cycle != CycleHours && r.CycleHours != 0:
		return Rule{}, fmt.Errorf("cycle_hours is only for cycle %s", CycleHours)
	case len(r.Note) > MaxNoteBytes:
		return Rule{}, fmt.Errorf("note must have at most %d bytes", MaxNoteBytes)
	}
	if r.ModelPattern != "" {
		p, err := ParsePattern(r.ModelPattern)
		if err != nil {
			return Rule{}, err
		}
		r.ModelPattern = p.String()
	}
	return r, nil
}

func CheckConfigID(id string) error {
	if !configID.MatchString(id) {
		return errors.New("id must have 1 to 64 characters from A-Z, a-z, 0-9, dot, underscore and hyphen")
	}
	if strings.HasPrefix(id, StoredIDPrefix) {
		return fmt.Errorf("id must not start with %s, which marks stored budgets", StoredIDPrefix)
	}
	return nil
}
