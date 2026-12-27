package hook

import (
	"fmt"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func (g *Guard) PolicyTable(p Part[contract.Policy]) (contract.PolicyTable, error) {
	site := Site{Method: PolicyTable, PluginID: p.PluginID}
	table, err := Do(g, site, func() (contract.PolicyTable, error) {
		return p.Impl.Table()
	})
	if v := g.Read(site, Stop{}, err); v.Kind != VerdictOK {
		return contract.PolicyTable{}, fmt.Errorf("read policy table: %w", v.Err)
	}
	return table, nil
}

func (g *Guard) KindDefaults(p Part[contract.Kind]) (contract.GovernanceDefaults, error) {
	site := Site{Method: KindCall, PluginID: p.PluginID}
	defaults, err := Do(g, site, func() (contract.GovernanceDefaults, error) {
		return p.Impl.Defaults(), nil
	})
	if v := g.Read(site, Stop{}, err); v.Kind != VerdictOK {
		return contract.GovernanceDefaults{}, fmt.Errorf("read kind defaults: %w", v.Err)
	}
	return defaults, nil
}
