package contract

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
)

type Unit string

const (
	UnitToken Unit = "token"

	UnitCount Unit = "count"

	UnitSecond Unit = "second"

	UnitCredit Unit = "credit"
)

func (u Unit) valid() bool {
	switch u {
	case UnitToken, UnitCount, UnitSecond, UnitCredit:
		return true
	}
	return false
}

type Measure struct {
	Name string
	Unit Unit

	Role Role
}

type Role uint8

const (
	RoleNone Role = iota

	RoleInput

	RoleCacheRead

	RoleCacheWrite
)

type Source string

const (
	SourceMeasured Source = "measured"

	SourceEstimated Source = "estimated"

	SourceUnavailable Source = "unavailable"
)

func (s Source) valid() bool {
	switch s {
	case SourceMeasured, SourceEstimated, SourceUnavailable:
		return true
	}
	return false
}

type Quantity struct {
	Value  float64
	Source Source
}

type Usage map[string]Quantity

func ValidateUsage(declared []Measure, u Usage) error {
	units := make(map[string]Unit, len(declared))
	for _, m := range declared {
		if m.Name == "" {
			return errors.New("measure with an empty name")
		}
		if _, dup := units[m.Name]; dup {
			return fmt.Errorf("measure %q declared twice", m.Name)
		}
		if !m.Unit.valid() {
			return fmt.Errorf("measure %q has unit %q, not one of token, count, second, credit", m.Name, m.Unit)
		}
		units[m.Name] = m.Unit
	}

	for _, name := range slices.Sorted(maps.Keys(u)) {
		q := u[name]
		if _, ok := units[name]; !ok {
			return fmt.Errorf("usage names measure %q, which the call kind does not declare", name)
		}
		if !q.Source.valid() {
			return fmt.Errorf("usage of %q has source %q, not one of measured, estimated, unavailable", name, q.Source)
		}
		if math.IsNaN(q.Value) || math.IsInf(q.Value, 0) || q.Value < 0 {
			return fmt.Errorf("usage of %q is %v, not a finite non-negative number", name, q.Value)
		}
		if q.Source == SourceUnavailable && q.Value != 0 {
			return fmt.Errorf("usage of %q is %v with source unavailable, which has no value", name, q.Value)
		}
	}
	return nil
}

func MergeUsage(earlier, later Usage) Usage {
	out := make(Usage, len(earlier)+len(later))
	maps.Copy(out, earlier)
	for name, q := range later {
		if _, have := out[name]; !have || q.Value > 0 {
			out[name] = q
		}
	}
	return out
}

func Counted(u Usage) bool {
	for _, q := range u {
		if q.Value > 0 {
			return true
		}
	}
	return false
}
