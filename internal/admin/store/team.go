package store

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	OriginConfig = "config"
	OriginStore  = "store"
)

const (
	personalProjectPrefix = "~"
	reservedProject       = "none"
	deadlineNone          = "none"
	maxGroupDescription   = 512
)

type GroupSettings struct {
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	SourceAccess *SourceAccess `json:"source_access"`
	ModelAccess  *ModelAccess  `json:"model_access"`
}

type Group struct {
	ID string `json:"id"`
	GroupSettings
	Members   []string  `json:"members"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (g Group) clone() Group {
	g.SourceAccess = g.SourceAccess.clone()
	g.ModelAccess = g.ModelAccess.clone()
	g.Members = slices.Clone(g.Members)
	return g
}

type ProjectSettings struct {
	Policy         string   `json:"policy,omitempty"`
	Deadline       string   `json:"deadline,omitempty"`
	Models         []string `json:"models,omitempty"`
	Accounts       []string `json:"accounts,omitempty"`
	MaxConcurrency *int     `json:"max_concurrency,omitempty"`
	QueueLimit     *int     `json:"queue_limit,omitempty"`
	QueueWaitS     *int     `json:"queue_wait_s,omitempty"`
}

type Project struct {
	Name   string `json:"name"`
	Origin string `json:"origin"`
	ProjectSettings
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (p Project) clone() Project {
	p.ProjectSettings = p.ProjectSettings.clone()
	return p
}

func (p ProjectSettings) clone() ProjectSettings {
	p.Models = slices.Clone(p.Models)
	p.Accounts = slices.Clone(p.Accounts)
	p.MaxConcurrency = clonePointer(p.MaxConcurrency)
	p.QueueLimit = clonePointer(p.QueueLimit)
	p.QueueWaitS = clonePointer(p.QueueWaitS)
	return p
}

func (p ProjectSettings) DeadlineDuration() *time.Duration {
	d, err := parseDeadline(p.Deadline)
	if err != nil {
		return nil
	}
	return d
}

type Membership struct {
	UserID      string    `json:"user_id"`
	ProjectName string    `json:"project_name"`
	CreatedAt   time.Time `json:"created_at,omitzero"`
}

type UserOverrides struct {
	ExtraSources    *SourceAccess `json:"extra_sources"`
	RestrictSources *SourceAccess `json:"restrict_sources"`
	ExtraModels     *ModelAccess  `json:"extra_models"`
	RestrictModels  *ModelAccess  `json:"restrict_models"`
}

type cloner[T any] interface{ clone() T }

func sortedValues[T cloner[T]](m map[string]*T) []T {
	out := make([]T, 0, len(m))
	for _, key := range slices.Sorted(maps.Keys(m)) {
		out = append(out, (*m[key]).clone())
	}
	return out
}

func clonePointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func PersonalProjectName(username string) string { return personalProjectPrefix + username }

func ValidateProjectName(name string) error {
	if name == "" || strings.TrimSpace(name) != name || strings.HasPrefix(name, personalProjectPrefix) || !utf8.ValidString(name) {
		return ErrInvalidProjectName
	}
	if err := contract.ValidateTags(map[string]string{contract.TagProject: name}); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidProjectName, err)
	}
	return nil
}

func parseDeadline(raw string) (*time.Duration, error) {
	switch raw {
	case "":
		return nil, nil
	case deadlineNone:
		return new(time.Duration), nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return nil, fmt.Errorf("%w: deadline must be none or a nonnegative duration", ErrInvalidProject)
	}
	return &d, nil
}

func normalizeProjectSettings(in ProjectSettings) (ProjectSettings, error) {
	out := in.clone()
	deadline, err := parseDeadline(in.Deadline)
	if err != nil {
		return out, err
	}
	if deadline != nil {
		out.Deadline = deadlineNone
		if *deadline > 0 {
			out.Deadline = deadline.String()
		}
	}
	if err := checkProjectList("models", in.Models, modelkey.Key); err != nil {
		return out, err
	}
	if err := checkProjectList("accounts", in.Accounts, func(id string) string { return id }); err != nil {
		return out, err
	}
	concurrent := in.MaxConcurrency != nil && *in.MaxConcurrency > 0
	for _, limit := range []struct {
		field   string
		value   *int
		ceiling int
		queues  bool
	}{
		{"max_concurrency", in.MaxConcurrency, admission.CeilingConcurrency, false},
		{"queue_limit", in.QueueLimit, admission.CeilingQueueLimit, true},
		{"queue_wait_s", in.QueueWaitS, int(admission.CeilingQueueWait / time.Second), true},
	} {
		if limit.value == nil {
			continue
		}
		if n := *limit.value; n < 0 || n > limit.ceiling {
			return out, fmt.Errorf("%w: %s is %d, it must be from 0 (no limit) to %d", ErrInvalidProject, limit.field, n, limit.ceiling)
		}
		if limit.queues && *limit.value > 0 && !concurrent {
			return out, fmt.Errorf("%w: %s needs max_concurrency above 0", ErrInvalidProject, limit.field)
		}
	}
	return out, nil
}

func checkProjectList(field string, entries []string, key func(string) string) error {
	if entries != nil && len(entries) == 0 {
		return fmt.Errorf("%w: %s is empty", ErrInvalidProject, field)
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		k := key(entry)
		if k == "" {
			return fmt.Errorf("%w: %s has an empty entry", ErrInvalidProject, field)
		}
		if _, dup := seen[k]; dup {
			return fmt.Errorf("%w: %s lists %q twice", ErrInvalidProject, field, entry)
		}
		seen[k] = struct{}{}
	}
	return nil
}

func normalizeGroupSettings(in GroupSettings) (GroupSettings, error) {
	if !identifierRule.MatchString(in.Name) {
		return in, fmt.Errorf("%w: name must be 1 to 64 lowercase letters, digits, '_' or '-'", ErrInvalidGroup)
	}
	if !utf8.ValidString(in.Description) || utf8.RuneCountInString(in.Description) > maxGroupDescription {
		return in, fmt.Errorf("%w: description must be at most %d characters", ErrInvalidGroup, maxGroupDescription)
	}
	if in.SourceAccess == nil {
		in.SourceAccess = &SourceAccess{}
	}
	if in.ModelAccess == nil {
		in.ModelAccess = &ModelAccess{All: true}
	}
	var err error
	if in.SourceAccess, err = NormalizeSourceAccess(in.SourceAccess); err != nil {
		return in, err
	}
	in.ModelAccess, err = NormalizeModelAccess(in.ModelAccess)
	return in, err
}

func (s *Store) putGroupLocked(g Group) {
	cp := g.clone()
	s.groups[cp.ID] = &cp
}

func (s *Store) putProjectLocked(p Project) {
	cp := p.clone()
	s.projects[cp.Name] = &cp
}

func (s *Store) putMembershipLocked(m Membership) {
	projects := maps.Clone(s.memberships[m.UserID])
	if projects == nil {
		projects = make(map[string]Membership)
	}
	projects[m.ProjectName] = m
	s.memberships[m.UserID] = projects
}

func (s *Store) dropMembershipLocked(userID, project string) {
	if _, ok := s.memberships[userID][project]; !ok {
		return
	}
	projects := maps.Clone(s.memberships[userID])
	delete(projects, project)
	s.memberships[userID] = projects
}

func (s *Store) dropProjectMembershipsLocked(project string) {
	for userID := range s.memberships {
		s.dropMembershipLocked(userID, project)
	}
}

func (s *Store) membershipsLocked() []Membership {
	var out []Membership
	for _, userID := range slices.Sorted(maps.Keys(s.memberships)) {
		out = append(out, sortedMemberships(maps.Values(s.memberships[userID]))...)
	}
	return out
}

func (s *Store) applyTeamEventLocked(ev auditEvent) {
	if ev.Group != nil {
		s.putGroupLocked(*ev.Group)
	}
	if ev.DeleteGroupID != "" {
		delete(s.groups, ev.DeleteGroupID)
	}
	if ev.Project != nil {
		if _, exists := s.projects[ev.Project.Name]; !exists {
			s.dropProjectMembershipsLocked(ev.Project.Name)
		}
		s.putProjectLocked(*ev.Project)
	}
	if ev.DeleteProject != "" {
		delete(s.projects, ev.DeleteProject)
		s.dropProjectMembershipsLocked(ev.DeleteProject)
	}
	if ev.Membership != nil {
		s.putMembershipLocked(*ev.Membership)
	}
	if ev.RemoveMembership != nil {
		s.dropMembershipLocked(ev.RemoveMembership.UserID, ev.RemoveMembership.ProjectName)
	}
}

func (s *Store) SetUserOverrides(userID string, overrides UserOverrides, actor AuditActor, now time.Time) (User, error) {
	extraSources, err := NormalizeSourceAccess(overrides.ExtraSources)
	if err != nil {
		return User{}, err
	}
	restrictSources, err := NormalizeSourceAccess(overrides.RestrictSources)
	if err != nil {
		return User{}, err
	}
	extraModels, err := NormalizeModelAccess(overrides.ExtraModels)
	if err != nil {
		return User{}, err
	}
	restrictModels, err := NormalizeModelAccess(overrides.RestrictModels)
	if err != nil {
		return User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.users[userID]
	if !ok {
		return User{}, ErrUserNotFound
	}
	if cur.Role != RoleMember && (extraSources != nil || extraModels != nil) {
		return User{}, ErrExtraAccessForbidden
	}
	next := cur.clone()
	next.ExtraSources, next.RestrictSources = extraSources, restrictSources
	next.ExtraModels, next.RestrictModels = extraModels, restrictModels
	next.UpdatedAt = now.UTC()
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: "set_user_overrides", Actor: actor, User: &next}, false); err != nil {
		return User{}, err
	}
	return next, nil
}

func (s *Store) groupNameTakenLocked(name, exceptID string) bool {
	for id, g := range s.groups {
		if id != exceptID && g.Name == name {
			return true
		}
	}
	return false
}

func (s *Store) CreateGroup(settings GroupSettings, members []string, actor AuditActor, now time.Time) (Group, error) {
	settings, err := normalizeGroupSettings(settings)
	if err != nil {
		return Group{}, err
	}
	id, err := randomID("grp_")
	if err != nil {
		return Group{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.groupNameTakenLocked(settings.Name, "") {
		return Group{}, ErrNameConflict
	}
	members = sortedUnique(members)
	if err := s.checkUsersLocked(members); err != nil {
		return Group{}, err
	}
	g := Group{ID: id, GroupSettings: settings, Members: members, CreatedAt: now.UTC()}
	return s.commitGroupLocked("create_group", g, actor, now)
}

func (s *Store) commitGroupLocked(op string, g Group, actor AuditActor, now time.Time) (Group, error) {
	g.UpdatedAt = now.UTC()
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: op, Actor: actor, Group: &g}, false); err != nil {
		return Group{}, err
	}
	return g, nil
}

func (s *Store) UpdateGroup(groupID string, settings GroupSettings, actor AuditActor, now time.Time) (Group, error) {
	return s.replaceGroup(groupID, settings, nil, actor, now)
}

func (s *Store) ReplaceGroup(groupID string, settings GroupSettings, members []string, actor AuditActor, now time.Time) (Group, error) {
	return s.replaceGroup(groupID, settings, &members, actor, now)
}

func (s *Store) replaceGroup(groupID string, settings GroupSettings, members *[]string, actor AuditActor, now time.Time) (Group, error) {
	settings, err := normalizeGroupSettings(settings)
	if err != nil {
		return Group{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.groups[groupID]
	if !ok {
		return Group{}, ErrGroupNotFound
	}
	if s.groupNameTakenLocked(settings.Name, groupID) {
		return Group{}, ErrNameConflict
	}
	next := cur.clone()
	next.GroupSettings = settings
	if members != nil {
		next.Members = sortedUnique(*members)
		if err := s.checkUsersLocked(next.Members); err != nil {
			return Group{}, err
		}
	}
	return s.commitGroupLocked("update_group", next, actor, now)
}

func (s *Store) checkUsersLocked(userIDs []string) error {
	for _, userID := range userIDs {
		if _, ok := s.users[userID]; !ok {
			return ErrUserNotFound
		}
	}
	return nil
}

func (s *Store) DeleteGroup(groupID string, actor AuditActor, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.groups[groupID]; !ok {
		return ErrGroupNotFound
	}
	return s.commitLocked(auditEvent{At: now.UTC(), Op: "delete_group", Actor: actor, DeleteGroupID: groupID}, false)
}

func (s *Store) AddGroupMember(groupID, userID string, actor AuditActor, now time.Time) (Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.groups[groupID]
	if !ok {
		return Group{}, ErrGroupNotFound
	}
	if _, ok := s.users[userID]; !ok {
		return Group{}, ErrUserNotFound
	}
	next := cur.clone()
	if slices.Contains(next.Members, userID) {
		return next, nil
	}
	next.Members = sortedUnique(append(next.Members, userID))
	return s.commitGroupLocked("add_group_member", next, actor, now)
}

func (s *Store) RemoveGroupMember(groupID, userID string, actor AuditActor, now time.Time) (Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.groups[groupID]
	if !ok {
		return Group{}, ErrGroupNotFound
	}
	next := cur.clone()
	i := slices.Index(next.Members, userID)
	if i < 0 {
		return Group{}, ErrMembershipNotFound
	}
	next.Members = slices.Delete(next.Members, i, i+1)
	return s.commitGroupLocked("remove_group_member", next, actor, now)
}

func (s *Store) GetGroup(groupID string) (Group, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.groups[groupID]
	if !ok {
		return Group{}, false
	}
	return g.clone(), true
}

func (s *Store) ListGroups() []Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := sortedValues(s.groups)
	slices.SortFunc(out, func(a, b Group) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Store) ListUserGroups(userID string) []Group {
	return slices.DeleteFunc(s.ListGroups(), func(g Group) bool { return !slices.Contains(g.Members, userID) })
}

func (s *Store) CreateProject(name string, settings ProjectSettings, conflictCheck func(name string) bool, actor AuditActor, now time.Time) (Project, error) {
	if err := ValidateProjectName(name); err != nil {
		return Project{}, err
	}
	settings, err := normalizeProjectSettings(settings)
	if err != nil {
		return Project{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.projects[name]; exists || conflictCheck != nil && conflictCheck(name) {
		return Project{}, ErrNameConflict
	}
	p := Project{Name: name, Origin: OriginStore, ProjectSettings: settings, CreatedAt: now.UTC()}
	return s.commitProjectLocked("create_project", p, actor, now)
}

func (s *Store) commitProjectLocked(op string, p Project, actor AuditActor, now time.Time) (Project, error) {
	p.UpdatedAt = now.UTC()
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: op, Actor: actor, Project: &p}, false); err != nil {
		return Project{}, err
	}
	return p, nil
}

func (s *Store) UpdateProject(name string, settings ProjectSettings, actor AuditActor, now time.Time) (Project, error) {
	settings, err := normalizeProjectSettings(settings)
	if err != nil {
		return Project{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.projectLocked(name)
	if !ok {
		return Project{}, ErrProjectNotFound
	}
	cur.ProjectSettings = settings
	return s.commitProjectLocked("update_project", cur, actor, now)
}

func (s *Store) DeleteProject(name string, actor AuditActor, now time.Time) error {
	if err := ValidateProjectName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[name]; !ok {
		return ErrProjectNotFound
	}
	return s.commitLocked(auditEvent{At: now.UTC(), Op: "delete_project", Actor: actor, DeleteProject: name}, false)
}

func (s *Store) projectLocked(name string) (Project, bool) {
	if p, ok := s.projects[name]; ok {
		return p.clone(), true
	}
	username, personal := strings.CutPrefix(name, personalProjectPrefix)
	if !personal {
		return Project{}, false
	}
	owner, ok := s.users[s.byUsername[username]]
	if !ok {
		return Project{}, false
	}
	return Project{Name: name, Origin: OriginStore, CreatedAt: owner.CreatedAt, UpdatedAt: owner.CreatedAt}, true
}

func (s *Store) GetProject(name string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projectLocked(name)
}

func (s *Store) ListProjects() []Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.DeleteFunc(sortedValues(s.projects), func(p Project) bool {
		return strings.HasPrefix(p.Name, personalProjectPrefix)
	})
}

func (s *Store) ListPersonalProjects() []Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Project, 0, len(s.users))
	for _, u := range s.users {
		if u.Status != UserActive {
			continue
		}
		p, _ := s.projectLocked(PersonalProjectName(u.Username))
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Project) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Store) AddMembership(userID, project string, configProject func(name string) bool, actor AuditActor, now time.Time) (Membership, error) {
	if err := ValidateProjectName(project); err != nil {
		return Membership{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return Membership{}, ErrUserNotFound
	}
	if _, stored := s.projects[project]; !stored && (configProject == nil || !configProject(project)) {
		return Membership{}, ErrProjectNotFound
	}
	if m, ok := s.memberships[userID][project]; ok {
		return m, nil
	}
	m := Membership{UserID: userID, ProjectName: project, CreatedAt: now.UTC()}
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: "add_membership", Actor: actor, Membership: &m}, false); err != nil {
		return Membership{}, err
	}
	return m, nil
}

func (s *Store) RemoveMembership(userID, project string, actor AuditActor, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.memberships[userID][project]; !ok {
		return ErrMembershipNotFound
	}
	m := Membership{UserID: userID, ProjectName: project}
	return s.commitLocked(auditEvent{At: now.UTC(), Op: "remove_membership", Actor: actor, RemoveMembership: &m}, false)
}

func (s *Store) ListUserMemberships(userID string) []Membership {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedMemberships(maps.Values(s.memberships[userID]))
}

func (s *Store) ListProjectMemberships(project string) []Membership {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedMemberships(func(yield func(Membership) bool) {
		for _, projects := range s.memberships {
			if m, ok := projects[project]; ok && !yield(m) {
				return
			}
		}
	})
}

func sortedMemberships(in func(yield func(Membership) bool)) []Membership {
	out := slices.AppendSeq([]Membership{}, in)
	slices.SortFunc(out, func(a, b Membership) int {
		return cmp.Or(strings.Compare(a.UserID, b.UserID), strings.Compare(a.ProjectName, b.ProjectName))
	})
	return out
}
