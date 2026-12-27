package admin

import (
	"context"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
)

type configKey struct {
	ID        string   `json:"id"`
	Projects  []string `json:"projects"`
	BYOK      bool     `json:"byok"`
	NoProject *string  `json:"no_project"`
	Source    string   `json:"source"`
}

type keyReport struct {
	Keys     []configKey
	Listed   bool
	Complete bool
	Error    *string
}

func failedKeys(reason string) keyReport {
	return keyReport{Keys: []configKey{}, Error: &reason}
}

func (h *Handler) readKeys(ctx context.Context, view GatewayView, authPlugins []string) keyReport {
	provider, service, ok := view.Service(authapi.ServiceName)
	if !ok {
		return failedKeys("no_service")
	}
	lister, ok := service.(authapi.KeyLister)
	if !ok {
		return failedKeys("interface_mismatch")
	}
	infos, ok := h.callKeyLister(ctx, provider, lister)
	if !ok {
		return failedKeys("failed")
	}
	keys := make([]configKey, 0, len(infos))
	for _, info := range infos {
		projects := slices.Clone(info.Projects)
		if projects == nil {
			projects = []string{}
		}
		slices.Sort(projects)
		keys = append(keys, configKey{ID: info.ID, Projects: projects, BYOK: info.DirectKey, NoProject: optional(info.NoProject), Source: provider})
	}
	slices.SortStableFunc(keys, func(a, b configKey) int { return strings.Compare(a.ID, b.ID) })
	complete := true
	for _, id := range authPlugins {
		complete = complete && id == provider
	}
	return keyReport{Keys: keys, Listed: true, Complete: complete}
}

func (h *Handler) callKeyLister(ctx context.Context, provider string, lister authapi.KeyLister) (infos []authapi.KeyInfo, ok bool) {
	defer func() {
		if recover() != nil {
			h.log.Warn("auth key list failed", "plugin", provider, "failure", "panic")
			infos, ok = nil, false
		}
	}()
	infos, err := lister.ListKeys(ctx)
	if err != nil {
		h.log.Warn("auth key list failed", "plugin", provider, "failure", "error")
		return nil, false
	}
	return infos, true
}
