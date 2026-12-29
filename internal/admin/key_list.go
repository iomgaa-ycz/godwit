package admin

import (
	"context"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
)

type configKey struct {
	ID        string   `json:"id"`
	Projects  []string `json:"projects"`
	BYOK      bool     `json:"byok"`
	NoProject *string  `json:"no_project"`
	Source    string   `json:"source"`
	Origin    string   `json:"origin"`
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
	report := keyReport{Keys: []configKey{}}
	var providers []string
	for _, listed := range []struct{ service, origin string }{{authapi.ServiceName, store.OriginConfig}, {authapi.StoredKeysService, store.OriginStore}} {
		provider, service, ok := view.Service(listed.service)
		if !ok {
			continue
		}
		lister, ok := service.(authapi.KeyLister)
		if !ok {
			return failedKeys("interface_mismatch")
		}
		infos, failure := listKeys(ctx, lister)
		if failure != "" {
			h.log.Warn("auth key list failed", "plugin", provider, "failure", failure)
			return failedKeys("failed")
		}
		for _, info := range infos {
			projects := slices.Clone(info.Projects)
			if projects == nil {
				projects = []string{}
			}
			slices.Sort(projects)
			report.Keys = append(report.Keys, configKey{ID: info.ID, Projects: projects, BYOK: info.DirectKey, NoProject: optional(info.NoProject), Source: provider, Origin: listed.origin})
		}
		providers = append(providers, provider)
	}
	if len(providers) == 0 {
		return failedKeys("no_service")
	}
	slices.SortStableFunc(report.Keys, func(a, b configKey) int { return strings.Compare(a.ID, b.ID) })
	report.Listed = true
	report.Complete = !slices.ContainsFunc(authPlugins, func(id string) bool { return !slices.Contains(providers, id) })
	return report
}

func listKeys(ctx context.Context, lister authapi.KeyLister) (infos []authapi.KeyInfo, failure string) {
	defer func() {
		if recover() != nil {
			infos, failure = nil, "panic"
		}
	}()
	infos, err := lister.ListKeys(ctx)
	if err != nil {
		return nil, "error"
	}
	return infos, ""
}
