package store

import (
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"
)

type AuthSnapshot struct {
	users       map[string]*User
	groups      map[string][]*Group
	projects    map[string]*Project
	memberships map[string]map[string]Membership
	keys        map[string]*storedKey
	keyByHash   map[string]string

	configuresProject func(name string) bool
}

type KeyReject string

const (
	KeyRejectDisabled          KeyReject = "key_disabled"
	KeyRejectExpired           KeyReject = "key_expired"
	KeyRejectAddress           KeyReject = "address_not_allowed"
	KeyRejectProjectNotAllowed KeyReject = "project_not_allowed"
	KeyRejectProjectRequired   KeyReject = "project_required"
)

type KeyVerdict struct {
	Known           bool
	Reject          KeyReject
	KeyID           string
	OwnerID         string
	OwnerUsername   string
	Project         string
	DeclaredProject string
	AllowedAccounts []string
	AllowedModels   []string
}

func (s *Store) publishAuthLocked() {
	next := &AuthSnapshot{
		users:       maps.Clone(s.users),
		groups:      make(map[string][]*Group),
		projects:    maps.Clone(s.projects),
		memberships: maps.Clone(s.memberships),
		keys:        maps.Clone(s.keys),
		keyByHash:   maps.Clone(s.keyByHash),
	}
	for _, g := range s.groups {
		for _, userID := range g.Members {
			next.groups[userID] = append(next.groups[userID], g)
		}
	}
	s.auth.Store(next)
}

func (s *Store) AuthSnapshot() *AuthSnapshot { return s.auth.Load() }

func (a *AuthSnapshot) WithConfigProjects(configuresProject func(name string) bool) *AuthSnapshot {
	next := *a
	next.configuresProject = configuresProject
	return &next
}

func (s *Store) ResolveUserEffectiveAccess(userID string, tagSnap map[string][]string) (UserEffectiveAccess, error) {
	return s.AuthSnapshot().ResolveUserEffectiveAccess(userID, tagSnap)
}

func (s *Store) AuthenticateKey(plaintext string, peerIP netip.Addr, declaredProject string, tagSnap map[string][]string, now time.Time) KeyVerdict {
	return s.AuthSnapshot().AuthenticateKey(plaintext, peerIP, declaredProject, tagSnap, now)
}

func (a *AuthSnapshot) ResolveUserEffectiveAccess(userID string, tagSnap map[string][]string) (UserEffectiveAccess, error) {
	u, ok := a.users[userID]
	if !ok {
		return UserEffectiveAccess{}, ErrUserNotFound
	}
	return effectiveAccess(u, a.groups[userID], tagSnap), nil
}

func (a *AuthSnapshot) AuthenticateKey(plaintext string, peerIP netip.Addr, declaredProject string, tagSnap map[string][]string, now time.Time) KeyVerdict {
	if !strings.HasPrefix(plaintext, KeyPrefix) || len(plaintext) <= len(KeyPrefix) {
		return KeyVerdict{}
	}
	k, ok := a.keys[a.keyByHash[hashToken(plaintext)]]
	if !ok {
		return KeyVerdict{}
	}
	v := KeyVerdict{Known: true, KeyID: k.ID, OwnerID: k.OwnerID, AllowedAccounts: []string{}, AllowedModels: []string{}}
	owner, ok := a.users[k.OwnerID]
	if !ok {
		v.Reject = KeyRejectDisabled
		return v
	}
	v.OwnerUsername = owner.Username
	chain := a.chain(k)
	if v.Reject = checkChain(owner, chain, now); v.Reject != "" {
		return v
	}
	if slices.ContainsFunc(chain, func(k *storedKey) bool { return !k.allowsAddress(peerIP) }) {
		v.Reject = KeyRejectAddress
		return v
	}
	declared := strings.TrimSpace(declaredProject)
	project, reject := a.project(owner, chain, declared)
	if reject != "" {
		v.Reject = reject
		if declared != reservedProject {
			v.DeclaredProject = declared
		}
		return v
	}
	v.Project = project
	sources := userSources(owner, a.groups[owner.ID], tagSnap)
	models := userModels(owner, a.groups[owner.ID])
	for _, link := range chain {
		if !link.SourceAccess.unlimited() {
			sources = sources.intersect(resolveSources(link.SourceAccess, tagSnap))
		}
		if !link.ModelAccess.unlimited() {
			models = models.intersect(resolveModels(link.ModelAccess))
		}
	}
	v.AllowedAccounts, v.AllowedModels = sources.allowed(), models.allowed()
	return v
}

type UsableKey struct {
	ID        string
	Projects  []string
	NoProject KeyNoProject
}

func (a *AuthSnapshot) UsableKeys(now time.Time) []UsableKey {
	out := make([]UsableKey, 0, len(a.keys))
	for _, id := range slices.Sorted(maps.Keys(a.keys)) {
		k := a.keys[id]
		owner, ok := a.users[k.OwnerID]
		if !ok {
			continue
		}
		chain := a.chain(k)
		if checkChain(owner, chain, now) != "" {
			continue
		}
		usable := UsableKey{ID: id, Projects: []string{}, NoProject: k.NoProject}
		for _, project := range sortedUnique(k.usedProjects(PersonalProjectName(owner.Username))) {
			if _, reject := a.project(owner, chain, project); reject == "" {
				usable.Projects = append(usable.Projects, project)
			}
		}
		if k.BoundProject == "" {
			if _, reject := a.project(owner, chain, ""); reject != "" {
				usable.NoProject = NoProjectReject
			}
		}
		out = append(out, usable)
	}
	return out
}

func (a *AuthSnapshot) chain(k *storedKey) []*storedKey {
	chain := []*storedKey{k}
	if k.ParentID != "" {
		chain = append(chain, a.keys[k.ParentID])
	}
	return chain
}

func checkChain(owner *User, chain []*storedKey, now time.Time) KeyReject {
	if owner.Status != UserActive || slices.ContainsFunc(chain, func(k *storedKey) bool { return k == nil || k.Status != KeyActive }) {
		return KeyRejectDisabled
	}
	if slices.ContainsFunc(chain, func(k *storedKey) bool { return k.expired(now) }) {
		return KeyRejectExpired
	}
	return ""
}

func (a *AuthSnapshot) project(owner *User, chain []*storedKey, declared string) (string, KeyReject) {
	personal := PersonalProjectName(owner.Username)
	project := declared
	if project == "" {
		switch leaf := chain[0]; {
		case leaf.BoundProject != "":
			project = leaf.BoundProject
		case leaf.NoProject == NoProjectPersonal:
			project = personal
		case slices.ContainsFunc(chain, func(k *storedKey) bool { return k.NoProject != NoProjectAllow }):
			return "", KeyRejectProjectRequired
		default:
			return "", ""
		}
	}
	if slices.ContainsFunc(chain, func(k *storedKey) bool { return !k.allowsProject(project, personal) }) {
		return "", KeyRejectProjectNotAllowed
	}
	if !a.mayUseProject(owner, project) {
		return "", KeyRejectProjectNotAllowed
	}
	return project, ""
}

func (a *AuthSnapshot) mayUseProject(owner *User, project string) bool {
	if project == PersonalProjectName(owner.Username) {
		return true
	}
	_, member := a.memberships[owner.ID][project]
	return member && a.projectExists(project)
}

func (a *AuthSnapshot) projectExists(name string) bool {
	_, stored := a.projects[name]
	return stored || a.configuresProject != nil && a.configuresProject(name)
}
