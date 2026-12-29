package admin

import (
	"context"
	"net/http"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

type teamGroup struct {
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	SourceAccess *sourceAccessView `json:"source_access"`
	ModelAccess  *modelAccessView  `json:"model_access"`
	Members      []teamMember      `json:"members"`
	CreatedAt    *string           `json:"created_at"`
	UpdatedAt    *string           `json:"updated_at"`
}

type teamMember struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
}

func (h *Handler) teamMembers(userIDs []string) []teamMember {
	out := []teamMember{}
	for _, id := range userIDs {
		if u, ok := h.store.UserByID(id); ok {
			out = append(out, teamMember{UserID: id, Username: u.Username})
		}
	}
	return out
}

func (h *Handler) teamGroupView(g store.Group) teamGroup {
	return teamGroup{
		Name: g.Name, Description: g.Description, SourceAccess: sourceAccessJSON(g.SourceAccess), ModelAccess: modelAccessJSON(g.ModelAccess),
		Members: h.teamMembers(g.Members), CreatedAt: recordTime(g.CreatedAt), UpdatedAt: recordTime(g.UpdatedAt),
	}
}

func (h *Handler) groupNamed(name string) (store.Group, bool) {
	groups := h.store.ListGroups()
	i := slices.IndexFunc(groups, func(g store.Group) bool { return g.Name == name })
	if i < 0 {
		return store.Group{}, false
	}
	return groups[i], true
}

func (h *Handler) readGroups(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	items := []teamGroup{}
	for _, g := range h.store.ListGroups() {
		items = append(items, h.teamGroupView(g))
	}
	writeJSON(w, 200, map[string]any{"groups": items})
}

func (h *Handler) readGroup(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	g, ok := h.groupNamed(args.Path("name"))
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, h.teamGroupView(g))
}

func (c *teamCall) groupSettings(settings *store.GroupSettings, members *[]string) error {
	for _, decode := range []func() error{
		func() error { return decodeField(c.fields, "description", &settings.Description) },
		func() error { return decodeField(c.fields, "source_access", &settings.SourceAccess) },
		func() error { return decodeField(c.fields, "model_access", &settings.ModelAccess) },
		func() error { return decodeField(c.fields, "members", members) },
	} {
		if err := decode(); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) createGroup(_ context.Context, c *teamCall) (any, error) {
	name, err := c.text("name")
	if err != nil {
		return nil, err
	}
	settings, members := store.GroupSettings{Name: name}, []string{}
	if err := c.groupSettings(&settings, &members); err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	g, err := h.store.CreateGroup(settings, members, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	c.target = g.Name
	return h.teamGroupView(g), nil
}

func (h *Handler) targetGroup(c *teamCall, name string) (store.Group, error) {
	g, ok := h.groupNamed(name)
	if !ok {
		return store.Group{}, store.ErrGroupNotFound
	}
	c.target = g.Name
	return g, nil
}

func (h *Handler) updateGroup(_ context.Context, c *teamCall) (any, error) {
	name, err := c.changedText("name")
	if err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	cur, err := h.targetGroup(c, name)
	if err != nil {
		return nil, err
	}
	settings, members := cur.GroupSettings, cur.Members
	if err := c.groupSettings(&settings, &members); err != nil {
		return nil, err
	}
	if _, renamed := c.fields["new_name"]; renamed {
		if settings.Name, err = c.text("new_name"); err != nil {
			return nil, err
		}
	}
	g, err := h.store.ReplaceGroup(cur.ID, settings, members, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.teamGroupView(g), nil
}

func (h *Handler) deleteGroup(_ context.Context, c *teamCall) (any, error) {
	name, err := c.text("name")
	if err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	g, err := h.targetGroup(c, name)
	if err != nil {
		return nil, err
	}
	if err := h.store.DeleteGroup(g.ID, c.actor, c.now); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return map[string]string{"name": g.Name, "result": "deleted"}, nil
}
