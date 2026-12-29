package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

type teamKey struct {
	ID            string            `json:"id"`
	Prefix        string            `json:"prefix"`
	Name          string            `json:"name"`
	OwnerID       string            `json:"owner_id"`
	OwnerUsername string            `json:"owner_username"`
	ParentID      *string           `json:"parent_id"`
	Origin        string            `json:"origin"`
	BoundProject  *string           `json:"bound_project"`
	Projects      []string          `json:"projects"`
	NoProject     *string           `json:"no_project"`
	ModelAccess   *modelAccessView  `json:"model_access"`
	SourceAccess  *sourceAccessView `json:"source_access"`
	AllowedCIDRs  []string          `json:"allowed_cidrs"`
	Status        string            `json:"status"`
	CreatedAt     *string           `json:"created_at"`
	UpdatedAt     *string           `json:"updated_at"`
	ExpiresAt     *string           `json:"expires_at"`
	ArchivedAt    *string           `json:"archived_at"`
}

type issuedTeamKey struct {
	Key  string  `json:"key"`
	Item teamKey `json:"item"`
}

func recordTimeOf(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return recordTime(*t)
}

func (h *Handler) teamKeyView(k store.KeyMeta, now time.Time) teamKey {
	owner, _ := h.store.UserByID(k.OwnerID)
	return teamKey{
		ID: k.ID, Prefix: k.Prefix, Name: k.Name, OwnerID: k.OwnerID, OwnerUsername: owner.Username, ParentID: optional(k.ParentID), Origin: store.OriginStore,
		BoundProject: optional(k.BoundProject), Projects: nonNilStrings(k.Projects), NoProject: optional(string(k.NoProject)),
		ModelAccess: modelAccessJSON(k.ModelAccess), SourceAccess: sourceAccessJSON(k.SourceAccess), AllowedCIDRs: nonNilStrings(k.AllowedCIDRs),
		Status: keyStatus(k, now), CreatedAt: recordTime(k.CreatedAt), UpdatedAt: recordTime(k.UpdatedAt), ExpiresAt: recordTimeOf(k.ExpiresAt), ArchivedAt: recordTimeOf(k.ArchivedAt),
	}
}

func (h *Handler) readTeamKeys(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	archived, _ := args.query.Bool("include_archived")
	keys := h.store.ListKeys(archived)
	if owner, given := args.query.String("owner"); given {
		keys = h.store.ListUserKeys(owner, archived)
	}
	items, now := []teamKey{}, h.now()
	for _, k := range keys {
		items = append(items, h.teamKeyView(k, now))
	}
	writeJSON(w, 200, map[string]any{"keys": items})
}

func (h *Handler) readTeamKey(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	k, ok := h.store.GetKey(args.Path("id"))
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, h.teamKeyView(k, h.now()))
}

func (h *Handler) createTeamKey(ctx context.Context, c *teamCall) (any, error) {
	owner, err := c.text("owner_id")
	if err != nil {
		return nil, err
	}
	name, access, err := c.newKey()
	if err != nil {
		return nil, err
	}
	catalog, err := h.keyCatalog(ctx)
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.CreateKey(owner, name, access, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	c.target = k.ID
	return issuedTeamKey{Key: secret, Item: h.teamKeyView(k, c.now)}, nil
}

func (h *Handler) deriveTeamKey(ctx context.Context, c *teamCall) (any, error) {
	parent, err := h.targetKey(c, "parent_id")
	if err != nil {
		return nil, err
	}
	name, access, err := c.newKey()
	if err != nil {
		return nil, err
	}
	catalog, err := h.keyCatalog(ctx)
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.DeriveKey(parent.OwnerID, parent.ID, name, access, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	c.target = k.ID
	return issuedTeamKey{Key: secret, Item: h.teamKeyView(k, c.now)}, nil
}

func (h *Handler) targetKey(c *teamCall, field string) (store.KeyMeta, error) {
	id, err := c.text(field)
	if err != nil {
		return store.KeyMeta{}, err
	}
	k, ok := h.store.GetKey(id)
	if !ok {
		return store.KeyMeta{}, store.ErrKeyNotFound
	}
	c.target = k.ID
	return k, nil
}

func (h *Handler) rotateTeamKey(_ context.Context, c *teamCall) (any, error) {
	target, err := h.targetKey(c, "id")
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.RotateKey(target.OwnerID, target.ID, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return issuedTeamKey{Key: secret, Item: h.teamKeyView(k, c.now)}, nil
}

func (h *Handler) changeTeamKeyAccess(ctx context.Context, c *teamCall) (any, error) {
	if _, err := c.changedText("id"); err != nil {
		return nil, err
	}
	change, err := c.keyChange()
	if err != nil {
		return nil, err
	}
	target, err := h.targetKey(c, "id")
	if err != nil {
		return nil, err
	}
	catalog, err := h.keyCatalog(ctx)
	if err != nil {
		return nil, err
	}
	k, err := h.store.AdjustKeyAccess(target.OwnerID, target.ID, change, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.teamKeyView(k, c.now), nil
}

func (h *Handler) disableTeamKey(_ context.Context, c *teamCall) (any, error) {
	target, err := h.targetKey(c, "id")
	if err != nil {
		return nil, err
	}
	k, err := h.store.DisableKey(target.OwnerID, target.ID, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return map[string]string{"id": k.ID, "result": "disabled"}, nil
}
