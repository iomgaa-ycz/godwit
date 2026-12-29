package admin

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

var keyAccessFields = []string{"bound_project", "projects", "no_project", "model_access", "source_access", "expires_at", "allowed_cidrs"}

func applyKeyAccess(fields map[string]json.RawMessage, access *store.KeyAccess) error {
	if raw, given := fields["expires_at"]; given {
		at, err := parseExpiry(raw)
		if err != nil {
			return err
		}
		access.ExpiresAt = at
	}
	return errors.Join(
		decodeNullable(fields, "bound_project", &access.BoundProject), decodeNullable(fields, "projects", &access.Projects), decodeNullable(fields, "no_project", &access.NoProject),
		decodeNullable(fields, "model_access", &access.ModelAccess), decodeNullable(fields, "source_access", &access.SourceAccess), decodeNullable(fields, "allowed_cidrs", &access.AllowedCIDRs),
	)
}

func (c *teamCall) keyChange() (func(*store.KeyAccess), error) {
	if err := applyKeyAccess(c.fields, &store.KeyAccess{}); err != nil {
		return nil, err
	}
	return func(access *store.KeyAccess) { _ = applyKeyAccess(c.fields, access) }, nil
}

func (c *teamCall) newKey() (name string, access store.KeyAccess, err error) {
	if name, err = c.text("name"); err != nil {
		return "", access, err
	}
	return name, access, applyKeyAccess(c.fields, &access)
}

func (h *Handler) keyCatalog(ctx context.Context) (store.KeyCatalog, error) {
	catalog, models, err := h.scopedKeyCatalog(ctx, func(string) bool { return true })
	if err != nil {
		return store.KeyCatalog{}, err
	}
	view := h.reads.Gateway()
	defer view.Release()
	for _, m := range view.Models() {
		models[modelkey.Key(m.Model)] = struct{}{}
	}
	return catalog, nil
}

func (h *Handler) memberKeyCatalog(ctx context.Context, who principal) (store.KeyCatalog, error) {
	scope := h.memberScope(who)
	catalog, models, err := h.scopedKeyCatalog(ctx, scope.sees)
	if err != nil {
		return store.KeyCatalog{}, err
	}
	view := h.reads.Gateway()
	defer view.Release()
	served := maps.Clone(models)
	for _, m := range view.Models() {
		for _, fb := range m.Fallback {
			if _, ok := served[modelkey.Key(fb)]; ok && scope.access.AllowsModel(fb) {
				models[modelkey.Key(m.Model)] = struct{}{}
				break
			}
		}
	}
	return catalog, nil
}

func (h *Handler) scopedKeyCatalog(ctx context.Context, sees func(account string) bool) (catalog store.KeyCatalog, models map[string]struct{}, err error) {
	if !h.reads.ready() || h.team.SourceTags == nil || h.team.Projects == nil {
		return store.KeyCatalog{}, nil, errTeamUnwired
	}
	view := h.reads.Gateway()
	defer view.Release()
	static, err := staticKeyIDs(ctx, view)
	if err != nil {
		return store.KeyCatalog{}, nil, err
	}
	models = map[string]struct{}{}
	for _, a := range h.backend.AdminAccounts(h.now()) {
		if !sees(a.ID) {
			continue
		}
		for _, name := range a.Models {
			models[modelkey.Key(name)] = struct{}{}
		}
	}
	holds := func(set map[string]struct{}, key string) bool { _, ok := set[key]; return ok }
	return store.KeyCatalog{
		SourceTags:        h.sourceTags(),
		ModelExists:       func(name string) bool { return holds(models, modelkey.Key(name)) },
		IDTaken:           func(id string) bool { return holds(static, id) },
		ConfiguresProject: h.team.Projects.ConfiguresProject,
	}, models, nil
}

var errStaticKeyList = errors.New("the static key list is unavailable")

func staticKeyIDs(ctx context.Context, view GatewayView) (map[string]struct{}, error) {
	ids := map[string]struct{}{}
	_, service, ok := view.Service(authapi.ServiceName)
	if !ok {
		return ids, nil
	}
	lister, ok := service.(authapi.KeyLister)
	if !ok {
		return nil, errStaticKeyList
	}
	infos, failure := listKeys(ctx, lister)
	if failure != "" {
		return nil, errStaticKeyList
	}
	for _, info := range infos {
		ids[info.ID] = struct{}{}
	}
	return ids, nil
}

func keyStatus(k store.KeyMeta, now time.Time) string {
	if k.Status == store.KeyActive && k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return "expired"
	}
	return string(k.Status)
}
