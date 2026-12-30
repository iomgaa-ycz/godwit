package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const reasonKeyConflict = "static key id is already used by a stored key"

func runtimeProject(s store.ProjectSettings) engine.Project {
	p := engine.Project{Policy: s.Policy, Deadline: s.DeadlineDuration(), Models: slices.Clone(s.Models), Accounts: slices.Clone(s.Accounts)}
	limit := func(n *int) (int, bool) {
		if n == nil {
			return 0, false
		}
		return *n, true
	}
	var wait int
	p.Limits.MaxConcurrency, p.Written.MaxConcurrency = limit(s.MaxConcurrency)
	p.Limits.QueueLimit, p.Written.QueueLimit = limit(s.QueueLimit)
	wait, p.Written.QueueWait = limit(s.QueueWaitS)
	p.Limits.QueueWait = time.Duration(wait) * time.Second
	return p
}

func StoredProjects(identities *store.Store) map[string]engine.Project {
	out := map[string]engine.Project{}
	for _, p := range identities.ListProjects() {
		out[p.Name] = runtimeProject(p.ProjectSettings)
	}
	for _, u := range identities.ListUsers() {
		if p, ok := identities.GetProject(store.PersonalProjectName(u.Username)); ok {
			out[p.Name] = runtimeProject(p.ProjectSettings)
		}
	}
	return out
}

func CheckKeyIDs(ctx context.Context, identities *store.Store) func(*pluginrt.Set) error {
	ctx = context.WithoutCancel(ctx)
	return func(set *pluginrt.Set) error {
		service, _ := set.Service(authapi.ServiceName)
		lister, ok := service.(authapi.KeyLister)
		if !ok {
			return nil
		}
		infos, failure := listKeys(ctx, lister)
		if failure != "" {
			return fmt.Errorf("list the static keys: %s", failure)
		}
		var taken []string
		for _, info := range infos {
			if _, exists := identities.GetKey(info.ID); exists {
				taken = append(taken, info.ID)
			}
		}
		if len(taken) == 0 {
			return nil
		}
		slices.SortFunc(taken, strings.Compare)
		return &engine.ConflictError{Reason: reasonKeyConflict, Names: taken}
	}
}

type ProjectRuntime interface {
	ConfiguresProject(name string) bool
	ChangeStoredProject(name string, project *engine.Project, commit func() error) error
}

type ProjectWriter struct {
	Identities *store.Store
	Runtime    ProjectRuntime
}

func (w ProjectWriter) Create(name string, settings store.ProjectSettings, actor store.AuditActor, now time.Time) (store.Project, error) {
	return w.put(name, settings, func() (store.Project, error) {
		return w.Identities.CreateProject(name, settings, w.Runtime.ConfiguresProject, actor, now)
	})
}

func (w ProjectWriter) Update(name string, settings store.ProjectSettings, actor store.AuditActor, now time.Time) (store.Project, error) {
	return w.put(name, settings, func() (store.Project, error) {
		return w.Identities.UpdateProject(name, settings, actor, now)
	})
}

func (w ProjectWriter) Delete(name string, actor store.AuditActor, now time.Time) error {
	return w.Runtime.ChangeStoredProject(name, nil, func() error { //nolint:wrapcheck
		return w.Identities.DeleteProject(name, actor, now)
	})
}

func (w ProjectWriter) put(name string, settings store.ProjectSettings, commit func() (store.Project, error)) (store.Project, error) {
	var saved store.Project
	var saveErr error
	project := runtimeProject(settings)
	err := w.Runtime.ChangeStoredProject(name, &project, func() error {
		saved, saveErr = commit()
		return saveErr
	})
	switch conflict := (*engine.ConflictError)(nil); {
	case err == nil:
		return saved, nil
	case saveErr != nil:
		return store.Project{}, saveErr
	case errors.As(err, &conflict):
		return store.Project{}, fmt.Errorf("%w: %w", store.ErrNameConflict, err)
	default:
		return store.Project{}, fmt.Errorf("%w: %w", store.ErrInvalidProject, err)
	}
}
