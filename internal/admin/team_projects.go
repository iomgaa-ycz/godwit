package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type teamProject struct {
	Name           string        `json:"name"`
	Origin         string        `json:"origin"`
	IsPersonal     bool          `json:"is_personal"`
	Policy         *string       `json:"policy"`
	Deadline       *string       `json:"deadline"`
	Models         []string      `json:"models"`
	Accounts       []string      `json:"accounts"`
	MaxConcurrency *int          `json:"max_concurrency"`
	QueueLimit     *int          `json:"queue_limit"`
	QueueWaitS     *int          `json:"queue_wait_s"`
	Members        []projectSeat `json:"members"`
	CreatedAt      *string       `json:"created_at"`
	UpdatedAt      *string       `json:"updated_at"`
}

type projectSeat struct {
	teamMember
	GrantedAt *string `json:"granted_at"`
}

func (h *Handler) teamProjectView(p projectFacts) teamProject {
	s := p.settings
	out := teamProject{
		Name: p.name, Origin: p.origin, IsPersonal: p.personal(), Policy: optional(s.Policy), Deadline: optional(s.Deadline), Models: s.Models, Accounts: s.Accounts,
		MaxConcurrency: s.MaxConcurrency, QueueLimit: s.QueueLimit, QueueWaitS: s.QueueWaitS, Members: []projectSeat{},
		CreatedAt: recordTime(p.created), UpdatedAt: recordTime(p.updated),
	}
	for _, m := range h.store.ListProjectMemberships(p.name) {
		if u, ok := h.store.UserByID(m.UserID); ok {
			out.Members = append(out.Members, projectSeat{teamMember: teamMember{UserID: u.ID, Username: u.Username}, GrantedAt: recordTime(m.CreatedAt)})
		}
	}
	return out
}

func (h *Handler) readProjects(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	book, ok := h.projectBook()
	if !ok {
		h.unreadable(w)
		return
	}
	facts := make([]projectFacts, 0, len(book.config))
	for _, p := range book.config {
		facts = append(facts, p)
	}
	for _, p := range slices.Concat(h.store.ListProjects(), h.store.ListPersonalProjects()) {
		facts = append(facts, storedProjectFacts(p))
	}
	slices.SortFunc(facts, func(a, b projectFacts) int { return strings.Compare(a.name, b.name) })
	items := make([]teamProject, len(facts))
	for i, p := range facts {
		items[i] = h.teamProjectView(p)
	}
	writeJSON(w, 200, map[string]any{"projects": items})
}

func (h *Handler) readProject(w http.ResponseWriter, _ *http.Request, args routeArgs) {
	book, ok := h.projectBook()
	if !ok {
		h.unreadable(w)
		return
	}
	p, ok := book.find(args.Path("name"))
	if !ok {
		writeError(w, 404, "not_found")
		return
	}
	writeJSON(w, 200, h.teamProjectView(p))
}

func (c *teamCall) projectSettings(settings *store.ProjectSettings) error {
	return errors.Join(
		decodeNullable(c.fields, "policy", &settings.Policy), decodeNullable(c.fields, "deadline", &settings.Deadline),
		decodeNullable(c.fields, "models", &settings.Models), decodeNullable(c.fields, "accounts", &settings.Accounts),
		decodeNullable(c.fields, "max_concurrency", &settings.MaxConcurrency), decodeNullable(c.fields, "queue_limit", &settings.QueueLimit),
		decodeNullable(c.fields, "queue_wait_s", &settings.QueueWaitS),
	)
}

func (h *Handler) createProject(_ context.Context, c *teamCall) (any, error) {
	name, err := c.text("name")
	if err != nil {
		return nil, err
	}
	var settings store.ProjectSettings
	if err := c.projectSettings(&settings); err != nil {
		return nil, err
	}
	if err := store.ValidateProjectName(name); err != nil {
		return nil, err //nolint:wrapcheck
	}
	if h.team.Projects == nil {
		return nil, errTeamUnwired
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	p, err := h.projectWriter().Create(name, settings, c.actor, c.now)
	if err != nil {
		return nil, err
	}
	c.target = p.Name
	return h.teamProjectView(storedProjectFacts(p)), nil
}

func (h *Handler) projectWriter() ProjectWriter {
	return ProjectWriter{Identities: h.store, Runtime: h.team.Projects}
}

func (h *Handler) targetProject(c *teamCall, name string) (store.Project, error) {
	if h.team.Projects == nil {
		return store.Project{}, errTeamUnwired
	}
	if h.team.Projects.ConfiguresProject(name) {
		c.target = name
		return store.Project{}, errConfigReadOnly
	}
	p, ok := h.store.GetProject(name)
	if !ok {
		return store.Project{}, store.ErrProjectNotFound
	}
	c.target = p.Name
	return p, nil
}

func (h *Handler) updateProject(_ context.Context, c *teamCall) (any, error) {
	name, err := c.changedText("name")
	if err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	cur, err := h.targetProject(c, name)
	if err != nil {
		return nil, err
	}
	settings := cur.ProjectSettings
	if err := c.projectSettings(&settings); err != nil {
		return nil, err
	}
	p, err := h.projectWriter().Update(name, settings, c.actor, c.now)
	if errors.Is(err, store.ErrNameConflict) {
		return nil, errConfigReadOnly
	}
	if err != nil {
		return nil, err
	}
	return h.teamProjectView(storedProjectFacts(p)), nil
}

func (h *Handler) deleteProject(_ context.Context, c *teamCall) (any, error) {
	name, err := c.text("name")
	if err != nil {
		return nil, err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	if _, err := h.targetProject(c, name); err != nil {
		return nil, err
	}
	err = h.projectWriter().Delete(name, c.actor, c.now)
	switch conflict := (*engine.ConflictError)(nil); {
	case errors.As(err, &conflict):
		return nil, errConfigReadOnly
	case err != nil:
		return nil, err
	}
	return map[string]string{"name": name, "result": "deleted"}, nil
}

func (c *teamCall) seat() (userID, project string, err error) {
	if project, err = c.text("project"); err != nil {
		return "", "", err
	}
	if userID, err = c.text("user_id"); err != nil {
		return "", "", err
	}
	return userID, project, store.ValidateProjectName(project) //nolint:wrapcheck
}

func (h *Handler) grantProject(_ context.Context, c *teamCall) (any, error) {
	userID, project, err := c.seat()
	if err != nil {
		return nil, err
	}
	if h.team.Projects == nil {
		return nil, errTeamUnwired
	}
	if _, err := h.store.AddMembership(userID, project, h.team.Projects.ConfiguresProject, c.actor, c.now); err != nil {
		return nil, err //nolint:wrapcheck
	}
	c.target = userID + " " + project
	return map[string]string{"user_id": userID, "project": project, "result": "granted"}, nil
}

func (h *Handler) revokeProject(_ context.Context, c *teamCall) (any, error) {
	userID, project, err := c.seat()
	if err != nil {
		return nil, err
	}
	if err := h.store.RemoveMembership(userID, project, c.actor, c.now); err != nil {
		return nil, err //nolint:wrapcheck
	}
	c.target = userID + " " + project
	return map[string]string{"user_id": userID, "project": project, "result": "revoked"}, nil
}
