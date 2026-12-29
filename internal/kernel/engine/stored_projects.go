package engine

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const ReasonProjectConflict = "project name is already used by a stored project"

type ConflictError struct {
	Reason string
	Names  []string
}

func (e *ConflictError) Error() string {
	quoted := make([]string, len(e.Names))
	for i, name := range e.Names {
		quoted[i] = strconv.Quote(name)
	}
	return e.Reason + ": " + strings.Join(quoted, ", ")
}

func (o Options) configures(name string) bool {
	project, ok := o.Projects[name]
	return ok && !project.Stored || slices.Contains(o.ProjectNames, name)
}

func (o Options) storedProjects() map[string]Project {
	out := maps.Clone(o.Projects)
	maps.DeleteFunc(out, func(_ string, p Project) bool { return !p.Stored })
	return out
}

func (o Options) WithStoredProjects(stored map[string]Project) (Options, error) {
	projects := maps.Clone(o.Projects)
	maps.DeleteFunc(projects, func(_ string, p Project) bool { return p.Stored })
	if projects == nil && len(stored) > 0 {
		projects = make(map[string]Project, len(stored))
	}
	var taken []string
	for _, name := range slices.Sorted(maps.Keys(stored)) {
		if o.configures(name) {
			taken = append(taken, name)
			continue
		}
		project := stored[name]
		project.Stored = true
		projects[name] = project
	}
	if len(taken) > 0 {
		return o, &ConflictError{Reason: ReasonProjectConflict, Names: taken}
	}
	o.Projects = projects
	return o, nil
}

func (e *Engine) ConfiguresProject(name string) bool { return e.opts.Load().configures(name) }

func (e *Engine) ChangeStoredProject(name string, project *Project, commit func() error) error {
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	cur := *e.opts.Load()
	stored := cur.storedProjects()
	delete(stored, name)
	changed := cur
	changed.Projects = nil
	if project != nil {
		if stored == nil {
			stored = map[string]Project{}
		}
		p := *project
		p.Stored = true
		stored[name] = p
		changed.Projects = map[string]Project{name: p}
	}
	next, err := cur.WithStoredProjects(stored)
	if err != nil {
		return err
	}
	if err := prepareProjects(changed, e.log); err != nil {
		return err
	}
	if err := commit(); err != nil {
		return err
	}
	e.publishMu.Lock()
	e.gov.Configure(projectLimits(next.Projects))
	e.setOptions(next)
	e.publishMu.Unlock()
	warnProjectModels(e.log, changed, e.accounts.ServedKeys())
	warnUnknownAccounts(e.log, changed, accountIDs(e.accounts.Accounts()))
	return nil
}

func (e *Engine) SetPluginCheck(check func(*pluginrt.Set) error) error {
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	set, release := e.rt.Acquire()
	defer release()
	if err := check(set); err != nil {
		return err
	}
	e.pluginCheck = check
	return nil
}
