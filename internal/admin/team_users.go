package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type teamUser struct {
	ID                 string            `json:"id"`
	Username           string            `json:"username"`
	Role               store.Role        `json:"role"`
	Status             store.UserStatus  `json:"status"`
	MustChangePassword bool              `json:"must_change_password"`
	Groups             []string          `json:"groups"`
	Projects           []string          `json:"projects"`
	ExtraSources       *sourceAccessView `json:"extra_sources"`
	RestrictSources    *sourceAccessView `json:"restrict_sources"`
	ExtraModels        *modelAccessView  `json:"extra_models"`
	RestrictModels     *modelAccessView  `json:"restrict_models"`
	CreatedAt          *string           `json:"created_at"`
	UpdatedAt          *string           `json:"updated_at"`
}

func (h *Handler) teamUserView(u store.User) teamUser {
	out := teamUser{
		ID: u.ID, Username: u.Username, Role: u.Role, Status: u.Status, MustChangePassword: u.MustChangePassword, Groups: []string{}, Projects: []string{},
		ExtraSources: sourceAccessJSON(u.ExtraSources), RestrictSources: sourceAccessJSON(u.RestrictSources),
		ExtraModels: modelAccessJSON(u.ExtraModels), RestrictModels: modelAccessJSON(u.RestrictModels),
		CreatedAt: recordTime(u.CreatedAt), UpdatedAt: recordTime(u.UpdatedAt),
	}
	for _, g := range h.store.ListUserGroups(u.ID) {
		out.Groups = append(out.Groups, g.Name)
	}
	for _, m := range h.store.ListUserMemberships(u.ID) {
		out.Projects = append(out.Projects, m.ProjectName)
	}
	return out
}

func (h *Handler) readUsers(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	items := []teamUser{}
	for _, u := range h.store.ListUsers() {
		items = append(items, h.teamUserView(u))
	}
	writeJSON(w, 200, map[string]any{"users": items})
}

func (h *Handler) readUser(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	u, ok := h.store.UserByID(args.Path("id"))
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, h.teamUserView(u))
}

type passwordReplacement func(userID, password string, actor store.AuditActor, now time.Time) (store.User, error)

func (h *Handler) withPasswordHash(ctx context.Context, change func() (store.User, error)) (store.User, error) {
	release, ok := h.hashSlot(ctx)
	if !ok {
		return store.User{}, errHashBusy
	}
	defer release()
	return change()
}

func (h *Handler) publishPersonalProject(username string) {
	if h.team.Projects == nil {
		return
	}
	name := store.PersonalProjectName(username)
	if err := h.team.Projects.ChangeStoredProject(name, &engine.Project{}, func() error { return nil }); err != nil {
		h.log.Error("personal project was not published", "project", name, "err", err)
	}
}

func (h *Handler) createUser(ctx context.Context, c *teamCall) (any, error) {
	username, err := c.text("username")
	if err != nil {
		return nil, err
	}
	role, err := c.text("role")
	if err != nil {
		return nil, err
	}
	password, err := c.text("password")
	if err != nil {
		return nil, err
	}
	u, err := h.withPasswordHash(ctx, func() (store.User, error) {
		return h.store.CreateUser(username, password, store.Role(role), c.actor, h.now())
	})
	if err != nil {
		return nil, err
	}
	c.target = u.ID
	h.publishPersonalProject(u.Username)
	return h.teamUserView(u), nil
}

func (h *Handler) targetUser(c *teamCall, id string) (store.User, error) {
	u, ok := h.store.UserByID(id)
	if !ok {
		return store.User{}, store.ErrUserNotFound
	}
	c.target = u.ID
	return u, nil
}

func (h *Handler) changeUserRole(_ context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err != nil {
		return nil, err
	}
	role, err := c.text("role")
	if err != nil || store.ValidateRole(store.Role(role)) != nil {
		return nil, errBadRequest
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	target, err := h.targetUser(c, id)
	if err != nil {
		return nil, err
	}
	u, err := h.store.SetUserRole(target.ID, store.Role(role), c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.teamUserView(u), nil
}

func (h *Handler) resetUserPassword(ctx context.Context, c *teamCall) (any, error) {
	return h.replaceUserPassword(ctx, c, h.store.ResetUserPassword)
}

func (h *Handler) enableUser(ctx context.Context, c *teamCall) (any, error) {
	return h.replaceUserPassword(ctx, c, h.store.EnableUser)
}

func (h *Handler) replaceUserPassword(ctx context.Context, c *teamCall, replace passwordReplacement) (any, error) {
	id, err := c.text("id")
	if err != nil {
		return nil, err
	}
	password, err := c.text("password")
	if err != nil || store.ValidatePassword(password) != nil || id == c.args.who.user.ID {
		return nil, errBadRequest
	}
	if _, err := h.targetUser(c, id); err != nil {
		return nil, err
	}
	u, err := h.withPasswordHash(ctx, func() (store.User, error) { return replace(id, password, c.actor, h.now()) })
	if err != nil {
		return nil, err
	}
	h.sessions.revokeUser(id)
	return h.teamUserView(u), nil
}

func (h *Handler) disableUser(_ context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err != nil {
		return nil, err
	}
	target, err := h.targetUser(c, id)
	if err != nil {
		return nil, err
	}
	u, err := h.store.DisableUser(target.ID, c.actor, c.now)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	h.sessions.revokeUser(u.ID)
	return h.teamUserView(u), nil
}

func (h *Handler) changeUserAccess(_ context.Context, c *teamCall) (any, error) {
	id, err := c.changedText("id")
	if err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	u, err := h.targetUser(c, id)
	if err != nil {
		return nil, err
	}
	next := store.UserOverrides{ExtraSources: u.ExtraSources, RestrictSources: u.RestrictSources, ExtraModels: u.ExtraModels, RestrictModels: u.RestrictModels}
	for name, into := range map[string]**store.SourceAccess{"extra_sources": &next.ExtraSources, "restrict_sources": &next.RestrictSources} {
		if err := decodeNullable(c.fields, name, into); err != nil {
			return nil, err
		}
	}
	for name, into := range map[string]**store.ModelAccess{"extra_models": &next.ExtraModels, "restrict_models": &next.RestrictModels} {
		if err := decodeNullable(c.fields, name, into); err != nil {
			return nil, err
		}
	}
	if u, err = h.store.SetUserOverrides(id, next, c.actor, c.now); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return h.teamUserView(u), nil
}
