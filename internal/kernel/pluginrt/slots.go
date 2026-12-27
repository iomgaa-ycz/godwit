package pluginrt

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var (
	pathSlots   = []slot{slotIngress, slotKind, slotAuth, slotTransform, slotCache, slotMeter, slotStrategy, slotUpstream, slotTranslator}
	bypassSlots = []slot{slotPolicy, slotObserver, slotSink, slotStore, slotAPI}
)

type SlotInfo struct {
	Name   string
	OnPath bool
	Order  int
}

func SlotTable() []SlotInfo {
	out := make([]SlotInfo, 0, len(pathSlots)+len(bypassSlots))
	for i, s := range pathSlots {
		out = append(out, SlotInfo{Name: string(s), OnPath: true, Order: i + 1})
	}
	for i, s := range bypassSlots {
		out = append(out, SlotInfo{Name: string(s), Order: i + 1})
	}
	return out
}

func knownSlot(name string) bool {
	return slices.ContainsFunc(pathSlots, func(s slot) bool { return string(s) == name }) ||
		slices.ContainsFunc(bypassSlots, func(s slot) bool { return string(s) == name })
}

func checkSlots(m contract.Manifest) error {
	if m.Slots == nil {
		return fmt.Errorf("pluginrt: manifest %q does not declare Slots; a plugin that registers no slot declares an empty list", m.ID)
	}
	seen := make(map[string]bool, len(m.Slots))
	for _, name := range m.Slots {
		if !knownSlot(name) {
			return fmt.Errorf("pluginrt: manifest %q declares the unknown slot %q", m.ID, name)
		}
		if seen[name] {
			return fmt.Errorf("pluginrt: manifest %q declares the slot %q twice", m.ID, name)
		}
		seen[name] = true
	}
	return nil
}

func slotSet(parts []*part) map[string]bool {
	out := map[string]bool{}
	for _, p := range parts {
		out[string(p.key.slot)] = true
	}
	return out
}

func sameSlots(declared []string, got map[string]bool) error {
	want := make(map[string]bool, len(declared))
	for _, name := range declared {
		want[name] = true
	}
	var missing []string
	for _, name := range declared {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("pluginrt: the manifest declares the slots %s but nothing was registered in them", strings.Join(missing, ", "))
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if !want[name] {
			return fmt.Errorf("pluginrt: the plugin registered in the slot %s, which its manifest's Slots does not list", name)
		}
	}
	return nil
}

type ManifestInfo struct {
	ID      string
	Slots   []string
	Builtin bool
}

func (rt *Runtime) Manifests() []ManifestInfo {
	out := make([]ManifestInfo, 0, len(rt.manifests))
	for _, id := range slices.Sorted(maps.Keys(rt.manifests)) {
		m := rt.manifests[id]
		out = append(out, ManifestInfo{ID: id, Slots: slices.Clone(m.Slots), Builtin: m.Builtin})
	}
	return out
}

func (s *Set) MemberIDs() []string {
	out := make([]string, 0, len(s.members))
	for _, m := range s.members {
		out = append(out, m.id)
	}
	slices.Sort(out)
	return out
}

func (s *Set) ServiceProvider(name string) (string, bool) {
	v, ok := s.services[name]
	if !ok {
		return "", false
	}
	return v.by.id, true
}
