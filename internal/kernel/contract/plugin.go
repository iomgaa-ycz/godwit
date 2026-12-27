package contract

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"sync"
)

type Manifest struct {
	ID string

	Requires []string

	Provides []string

	Slots []string

	Builtin bool

	Apply func(Ctx) error
}

type Ctx interface {
	ID() string

	Config() json.RawMessage

	Registry() Registry

	OnDispose(f func())

	Provide(name string, v any) error

	Service(name string) (any, bool)

	Go(name string, run func(ctx context.Context) error) error

	Republisher() (Republisher, error)
}

var ErrRepublishBusy = errors.New("republish: a swap of the plugin set is under way, nothing was published; retry later")

type Republisher interface {
	Republish(fn func(Registry) error) error
}

type PluginState string

const (
	PluginOff PluginState = "off"

	PluginPending PluginState = "pending"

	PluginActive PluginState = "active"

	PluginFailed PluginState = "failed"

	PluginDisposed PluginState = "disposed"
)

type manifests struct {
	mu   sync.Mutex
	byID map[string]Manifest
}

var registered = &manifests{byID: map[string]Manifest{}}

func Register(m Manifest) { registered.add(m) }

func Registered() []Manifest { return registered.list() }

func (t *manifests) add(m Manifest) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if m.ID == "" {
		panic("contract: a plugin with no ID")
	}
	if _, dup := t.byID[m.ID]; dup {
		panic("contract: two plugins " + m.ID)
	}
	if m.Apply == nil {
		panic("contract: plugin " + m.ID + " has no Apply")
	}

	m.Requires = slices.Clone(m.Requires)
	m.Provides = slices.Clone(m.Provides)
	m.Slots = slices.Clone(m.Slots)
	t.byID[m.ID] = m
}

func (t *manifests) list() []Manifest {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Manifest, 0, len(t.byID))
	for _, m := range t.byID {
		m.Requires = slices.Clone(m.Requires)
		m.Provides = slices.Clone(m.Provides)
		m.Slots = slices.Clone(m.Slots)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
