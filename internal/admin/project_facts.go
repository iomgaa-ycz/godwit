package admin

import (
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type projectFacts struct {
	name, origin string
	settings     store.ProjectSettings
	created      time.Time
	updated      time.Time
}

func (p projectFacts) personal() bool {
	return strings.HasPrefix(p.name, store.PersonalProjectName(""))
}

func configProjectFacts(p engine.AdminProject) projectFacts {
	out := projectFacts{name: p.Name, origin: store.OriginConfig, settings: store.ProjectSettings{
		Policy: p.Policy, Models: p.Models, Accounts: p.Accounts, MaxConcurrency: p.MaxConcurrency, QueueLimit: p.QueueLimit, QueueWaitS: p.QueueWaitS,
	}}
	if p.Deadline != nil {
		out.settings.Deadline = deadlineText(*p.Deadline)
	}
	return out
}

func storedProjectFacts(p store.Project) projectFacts {
	return projectFacts{name: p.Name, origin: store.OriginStore, settings: p.ProjectSettings, created: p.CreatedAt, updated: p.UpdatedAt}
}

type projectBook struct {
	stored     *store.Store
	config     map[string]projectFacts
	configures func(string) bool
}

func (h *Handler) projectBook() (projectBook, bool) {
	if !h.reads.ready() || h.team.Projects == nil {
		return projectBook{}, false
	}
	view := h.reads.Gateway()
	defer view.Release()
	book := projectBook{stored: h.store, config: map[string]projectFacts{}, configures: h.team.Projects.ConfiguresProject}
	for _, p := range view.Projects() {
		if !p.Stored {
			book.config[p.Name] = configProjectFacts(p)
		}
	}
	return book, true
}

func (b projectBook) find(name string) (projectFacts, bool) {
	if p, ok := b.config[name]; ok {
		return p, true
	}
	if p, ok := b.stored.GetProject(name); ok {
		return storedProjectFacts(p), true
	}
	return projectFacts{name: name, origin: store.OriginConfig}, b.configures(name)
}
