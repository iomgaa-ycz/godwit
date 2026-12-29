package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

type myKey struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	OwnerID           string            `json:"owner_id"`
	ParentID          *string           `json:"parent_id"`
	Origin            string            `json:"origin"`
	BoundProject      *string           `json:"bound_project"`
	Projects          []string          `json:"projects"`
	NoProject         *string           `json:"no_project"`
	ModelAccess       *modelAccessView  `json:"model_access"`
	SourceAccess      *sourceAccessView `json:"source_access"`
	HasRevokedEntries bool              `json:"has_revoked_entries"`
	AllowedCIDRs      []string          `json:"allowed_cidrs"`
	Status            string            `json:"status"`
	CreatedAt         *string           `json:"created_at"`
	ExpiresAt         *string           `json:"expires_at"`
	ArchivedAt        *string           `json:"archived_at"`
}

type issuedMyKey struct {
	Key  string `json:"key"`
	Item myKey  `json:"item"`
}

func (h *Handler) myKeyView(stored store.KeyMeta, scope memberScope, now time.Time) myKey {
	k, revoked := store.RedactKeyForMember(stored, scope.access)
	return myKey{
		ID: k.ID, Name: k.Name, OwnerID: k.OwnerID, ParentID: optional(k.ParentID), Origin: store.OriginStore,
		BoundProject: optional(k.BoundProject), Projects: nonNilStrings(k.Projects), NoProject: optional(string(k.NoProject)),
		ModelAccess: modelAccessJSON(k.ModelAccess), SourceAccess: sourceAccessJSON(k.SourceAccess), HasRevokedEntries: revoked, AllowedCIDRs: nonNilStrings(k.AllowedCIDRs),
		Status: keyStatus(k, now), CreatedAt: recordTime(k.CreatedAt), ExpiresAt: recordTimeOf(k.ExpiresAt), ArchivedAt: recordTimeOf(k.ArchivedAt),
	}
}

func (h *Handler) readMyKeys(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	archived, _ := args.query.Bool("include_archived")
	keys, scope := h.store.ListUserKeys(args.who.user.ID, archived), h.memberScope(args.who)
	items, now := []myKey{}, h.now()
	for _, k := range keys {
		items = append(items, h.myKeyView(k, scope, now))
	}
	writeJSON(w, 200, map[string]any{"keys": items})
}

func (h *Handler) readMyKey(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	k, ok := h.store.GetUserKey(args.who.user.ID, args.Path("id"))
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, h.myKeyView(k, h.memberScope(args.who), h.now()))
}

func (h *Handler) issuedMyKey(c *teamCall, secret string, k store.KeyMeta) issuedMyKey {
	c.target = k.ID
	return issuedMyKey{Key: secret, Item: h.myKeyView(k, h.memberScope(c.args.who), c.now)}
}

func (h *Handler) createMyKey(ctx context.Context, c *teamCall) (any, error) {
	name, access, err := c.newKey()
	if err != nil {
		return nil, err
	}
	catalog, err := h.memberKeyCatalog(ctx, c.args.who)
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.CreateKey(c.args.who.user.ID, name, access, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.issuedMyKey(c, secret, k), nil
}

func (h *Handler) deriveMyKey(ctx context.Context, c *teamCall) (any, error) {
	parent, err := h.ownKey(c, "parent_id")
	if err != nil {
		return nil, err
	}
	name, access, err := c.newKey()
	if err != nil {
		return nil, err
	}
	catalog, err := h.memberKeyCatalog(ctx, c.args.who)
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.DeriveKey(parent.OwnerID, parent.ID, name, access, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.issuedMyKey(c, secret, k), nil
}

func (h *Handler) ownKey(c *teamCall, field string) (store.KeyMeta, error) {
	id, err := c.text(field)
	if err != nil {
		return store.KeyMeta{}, err
	}
	k, ok := h.store.GetUserKey(c.args.who.user.ID, id)
	if !ok {
		return store.KeyMeta{}, store.ErrKeyNotFound
	}
	c.target = k.ID
	return k, nil
}

func (h *Handler) rotateMyKey(_ context.Context, c *teamCall) (any, error) {
	target, err := h.ownKey(c, "id")
	if err != nil {
		return nil, err
	}
	secret, k, err := h.store.RotateKey(target.OwnerID, target.ID, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.issuedMyKey(c, secret, k), nil
}

func (h *Handler) narrowMyKey(ctx context.Context, c *teamCall) (any, error) {
	if _, err := c.changedText("id"); err != nil {
		return nil, err
	}
	change, err := c.keyChange()
	if err != nil {
		return nil, err
	}
	target, err := h.ownKey(c, "id")
	if err != nil {
		return nil, err
	}
	catalog, err := h.memberKeyCatalog(ctx, c.args.who)
	if err != nil {
		return nil, err
	}
	k, err := h.store.NarrowKeyAccess(target.OwnerID, target.ID, change, catalog, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.myKeyView(k, h.memberScope(c.args.who), c.now), nil
}

func (h *Handler) disableMyKey(_ context.Context, c *teamCall) (any, error) {
	target, err := h.ownKey(c, "id")
	if err != nil {
		return nil, err
	}
	k, err := h.store.DisableKey(target.OwnerID, target.ID, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return map[string]string{"id": k.ID, "result": "disabled"}, nil
}
