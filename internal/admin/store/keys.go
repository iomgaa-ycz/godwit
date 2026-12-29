package store

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const KeyPrefix = "gwk_"

const (
	MaxActiveKeysPerUser = 32
	MaxActiveChildKeys   = 16
	KeyCreateLimit       = 10
	KeyCreateWindow      = time.Minute
)

type KeyStatus string

const (
	KeyActive   KeyStatus = "active"
	KeyDisabled KeyStatus = "disabled"
)

type KeyNoProject string

const (
	NoProjectAllow    KeyNoProject = "allow"
	NoProjectReject   KeyNoProject = "reject"
	NoProjectPersonal KeyNoProject = "personal"
)

type KeyAccess struct {
	BoundProject string        `json:"bound_project,omitempty"`
	Projects     []string      `json:"projects,omitempty"`
	NoProject    KeyNoProject  `json:"no_project,omitempty"`
	ModelAccess  *ModelAccess  `json:"model_access,omitempty"`
	SourceAccess *SourceAccess `json:"source_access,omitempty"`
	ExpiresAt    *time.Time    `json:"expires_at,omitempty"`
	AllowedCIDRs []string      `json:"allowed_cidrs,omitempty"`
}

type KeyMeta struct {
	ID       string `json:"id"`
	Prefix   string `json:"prefix"`
	Name     string `json:"name"`
	OwnerID  string `json:"owner_id"`
	ParentID string `json:"parent_id,omitempty"`
	KeyAccess
	Status     KeyStatus  `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
}

type KeyCatalog struct {
	SourceTags  map[string][]string
	ModelExists func(name string) bool
	IDTaken     func(id string) bool

	ConfiguresProject func(name string) bool
}

type storedKey struct {
	KeyMeta
	KeyHash string `json:"key_hash"`

	networks []netip.Prefix
}

func (a KeyAccess) clone() KeyAccess {
	a.Projects = slices.Clone(a.Projects)
	a.ModelAccess = a.ModelAccess.clone()
	a.SourceAccess = a.SourceAccess.clone()
	a.ExpiresAt = clonePointer(a.ExpiresAt)
	a.AllowedCIDRs = slices.Clone(a.AllowedCIDRs)
	return a
}

func (k KeyMeta) clone() KeyMeta {
	k.KeyAccess = k.KeyAccess.clone()
	k.ArchivedAt = clonePointer(k.ArchivedAt)
	return k
}

func (k storedKey) clone() storedKey {
	k.KeyMeta = k.KeyMeta.clone()
	return k
}

func (a KeyAccess) expired(now time.Time) bool {
	return a.ExpiresAt != nil && !now.Before(*a.ExpiresAt)
}

func (a KeyAccess) allowsProject(project, personal string) bool {
	if a.BoundProject != "" {
		return project == a.BoundProject
	}
	return slices.Contains(a.Projects, project) || project == personal && a.NoProject == NoProjectPersonal
}

func (a KeyAccess) usedProjects(personal string) []string {
	if a.BoundProject != "" {
		return []string{a.BoundProject}
	}
	if a.NoProject == NoProjectPersonal {
		return append([]string{personal}, a.Projects...)
	}
	return a.Projects
}

func (k *storedKey) allowsAddress(ip netip.Addr) bool {
	if len(k.AllowedCIDRs) == 0 {
		return true
	}
	ip = ip.Unmap().WithZone("")
	return slices.ContainsFunc(k.networks, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func parseNetwork(raw string) (netip.Prefix, error) {
	addr, err := netip.ParseAddr(raw)
	bits := addr.BitLen()
	if err != nil {
		p, perr := netip.ParsePrefix(raw)
		if perr != nil {
			return netip.Prefix{}, fmt.Errorf("%w: %q is not an IP address or CIDR range", ErrInvalidKeyAccess, raw)
		}
		addr, bits = p.Addr(), p.Bits()
	}
	if addr.Is4In6() {
		addr, bits = addr.Unmap(), bits-96
	}
	p := netip.PrefixFrom(addr, bits).Masked()
	if !p.IsValid() || addr.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("%w: %q is not an IP address or CIDR range", ErrInvalidKeyAccess, raw)
	}
	return p, nil
}

func parseNetworks(raw []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(raw))
	for _, entry := range raw {
		p, err := parseNetwork(entry)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func normalizeKeyAccess(in KeyAccess) (KeyAccess, error) {
	out := in
	out.Projects = sortedUnique(in.Projects)
	switch {
	case in.BoundProject != "":
		if len(in.Projects) > 0 || in.NoProject != "" {
			return out, fmt.Errorf("%w: a key bound to one project takes no projects and no no_project", ErrInvalidKeyAccess)
		}
	case in.NoProject == "":
		out.NoProject = NoProjectReject
	case in.NoProject != NoProjectAllow && in.NoProject != NoProjectReject && in.NoProject != NoProjectPersonal:
		return out, fmt.Errorf("%w: no_project must be allow, reject or personal", ErrInvalidKeyAccess)
	}
	var err error
	if out.ModelAccess, err = NormalizeModelAccess(in.ModelAccess); err != nil {
		return out, err
	}
	if out.SourceAccess, err = NormalizeSourceAccess(in.SourceAccess); err != nil {
		return out, err
	}
	if in.ExpiresAt != nil {
		v := in.ExpiresAt.UTC()
		out.ExpiresAt = &v
	}
	networks, err := parseNetworks(in.AllowedCIDRs)
	if err != nil {
		return out, err
	}
	out.AllowedCIDRs = make([]string, 0, len(networks))
	for _, p := range networks {
		out.AllowedCIDRs = append(out.AllowedCIDRs, p.String())
	}
	out.AllowedCIDRs = sortedUnique(out.AllowedCIDRs)
	return out, nil
}

func (s *Store) putKeyLocked(k storedKey) {
	cp := k.clone()
	cp.networks, _ = parseNetworks(cp.AllowedCIDRs)
	if old, ok := s.keys[cp.ID]; ok && old.KeyHash != cp.KeyHash {
		delete(s.keyByHash, old.KeyHash)
	}
	s.keys[cp.ID] = &cp
	s.keyByHash[cp.KeyHash] = cp.ID
}

func (s *Store) applyKeyEventLocked(ev auditEvent) {
	if ev.Key != nil {
		s.putKeyLocked(*ev.Key)
	}
	if ev.DisableKeyID == "" && ev.DisableUserKeys == "" {
		return
	}
	at := ev.At.UTC()
	for id, k := range s.keys {
		hit := ev.DisableKeyID != "" && (id == ev.DisableKeyID || k.ParentID == ev.DisableKeyID) ||
			ev.DisableUserKeys != "" && k.OwnerID == ev.DisableUserKeys
		if !hit || k.Status == KeyDisabled {
			continue
		}
		next := k.clone()
		next.Status, next.UpdatedAt, next.ArchivedAt = KeyDisabled, at, &at
		s.keys[id] = &next
	}
}

func newKeySecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate key: %w", err)
	}
	return KeyPrefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func (k *storedKey) setSecret(plaintext string) {
	k.Prefix, k.KeyHash = plaintext[:12], hashToken(plaintext)
}

func (s *Store) commitKeyLocked(op string, k storedKey, actor AuditActor, now time.Time) (KeyMeta, error) {
	k.UpdatedAt = now.UTC()
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: op, Actor: actor, Key: &k}, false); err != nil {
		return KeyMeta{}, err
	}
	return k.KeyMeta, nil
}

func (s *Store) CreateKey(ownerID, name string, access KeyAccess, catalog KeyCatalog, actor AuditActor, now time.Time) (plaintext string, meta KeyMeta, err error) {
	return s.issueKey("create_key", ownerID, name, access, catalog, actor, now, func() (*storedKey, error) { return nil, nil })
}

func (s *Store) DeriveKey(ownerID, parentID, name string, access KeyAccess, catalog KeyCatalog, actor AuditActor, now time.Time) (plaintext string, meta KeyMeta, err error) {
	return s.issueKey("derive_key", ownerID, name, access, catalog, actor, now, func() (*storedKey, error) {
		parent, ok := s.keys[parentID]
		switch {
		case !ok || parent.OwnerID != ownerID:
			return nil, ErrKeyNotFound
		case parent.ParentID != "":
			return nil, ErrKeyDepthExceeded
		case parent.Status != KeyActive || parent.expired(now):
			return nil, ErrKeyNotActive
		}
		return parent, nil
	})
}

func (s *Store) issueKey(op, ownerID, name string, access KeyAccess, catalog KeyCatalog, actor AuditActor, now time.Time, findParent func() (*storedKey, error)) (string, KeyMeta, error) {
	if err := ValidateKeyName(name); err != nil {
		return "", KeyMeta{}, err
	}
	access, err := normalizeKeyAccess(access)
	if err != nil {
		return "", KeyMeta{}, err
	}
	if access.expired(now) {
		return "", KeyMeta{}, ErrInvalidExpiry
	}
	plaintext, err := newKeySecret()
	if err != nil {
		return "", KeyMeta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.users[ownerID]
	if !ok || owner.Status != UserActive {
		return "", KeyMeta{}, ErrUserNotFound
	}
	parent, err := findParent()
	if err != nil {
		return "", KeyMeta{}, err
	}
	if err := s.checkKeyScopeLocked(owner, parent, nil, access, catalog); err != nil {
		return "", KeyMeta{}, err
	}
	if err := s.checkKeyQuotaLocked(ownerID, parent, now); err != nil {
		return "", KeyMeta{}, err
	}
	id, err := s.newKeyIDLocked(catalog.IDTaken)
	if err != nil {
		return "", KeyMeta{}, err
	}
	k := storedKey{KeyMeta: KeyMeta{ID: id, Name: name, OwnerID: ownerID, KeyAccess: access, Status: KeyActive, CreatedAt: now.UTC()}}
	if parent != nil {
		k.ParentID = parent.ID
	}
	k.setSecret(plaintext)
	meta, err := s.commitKeyLocked(op, k, actor, now)
	if err != nil {
		return "", KeyMeta{}, err
	}
	return plaintext, meta, nil
}

func (s *Store) newKeyIDLocked(taken func(string) bool) (string, error) {
	for range 8 {
		id, err := randomID("key_")
		if err != nil {
			return "", err
		}
		if _, exists := s.keys[id]; !exists && (taken == nil || !taken(id)) {
			return id, nil
		}
	}
	return "", ErrNameConflict
}

func (s *Store) checkKeyLimitsLocked(ownerID string, parent *storedKey, now time.Time) error {
	active, children := 0, 0
	for _, k := range s.keys {
		if k.OwnerID != ownerID || k.Status != KeyActive || k.expired(now) {
			continue
		}
		active++
		if parent != nil && k.ParentID == parent.ID {
			children++
		}
	}
	if active >= MaxActiveKeysPerUser || children >= MaxActiveChildKeys {
		return ErrKeyLimitExceeded
	}
	return nil
}

func (s *Store) checkKeyQuotaLocked(ownerID string, parent *storedKey, now time.Time) error {
	if err := s.checkKeyLimitsLocked(ownerID, parent, now); err != nil {
		return err
	}
	recent := 0
	for _, k := range s.keys {
		if k.OwnerID == ownerID && now.Sub(k.CreatedAt).Abs() < KeyCreateWindow {
			recent++
		}
	}
	if recent >= KeyCreateLimit {
		return ErrKeyRateLimited
	}
	return nil
}

func (s *Store) checkKeyScopeLocked(owner *User, parent *storedKey, old *KeyAccess, next KeyAccess, catalog KeyCatalog) error {
	auth := s.auth.Load().WithConfigProjects(catalog.ConfiguresProject)
	personal := PersonalProjectName(owner.Username)
	if old == nil || old.BoundProject != next.BoundProject || old.NoProject != next.NoProject || !slices.Equal(old.Projects, next.Projects) {
		for _, project := range next.usedProjects(personal) {
			if !auth.mayUseProject(owner, project) || parent != nil && !parent.allowsProject(project, personal) {
				return ErrInvalidScope
			}
		}
		if next.NoProject == NoProjectAllow && parent != nil && parent.NoProject != NoProjectAllow {
			return ErrInvalidScope
		}
	}
	access := effectiveAccess(owner, auth.groups[owner.ID], catalog.SourceTags)
	if !next.ModelAccess.unlimited() && (old == nil || !reflect.DeepEqual(old.ModelAccess, next.ModelAccess)) {
		for _, model := range next.ModelAccess.Models {
			if !access.AllowsModel(model) || catalog.ModelExists != nil && !catalog.ModelExists(model) {
				return ErrInvalidScope
			}
			if parent != nil && !parent.ModelAccess.unlimited() && !containsModel(parent.ModelAccess.Models, model) {
				return ErrInvalidScope
			}
		}
	}
	if !next.SourceAccess.unlimited() && (old == nil || !reflect.DeepEqual(old.SourceAccess, next.SourceAccess)) {
		return checkSourceScope(access, parent, next.SourceAccess, catalog.SourceTags)
	}
	return nil
}

func checkSourceScope(access UserEffectiveAccess, parent *storedKey, next *SourceAccess, tagSnap map[string][]string) error {
	limited := parent != nil && !parent.SourceAccess.unlimited()
	var parentAccounts grantSet
	if limited {
		parentAccounts = resolveSources(parent.SourceAccess, tagSnap)
	}
	for _, id := range next.Accounts {
		if _, exists := tagSnap[id]; !exists || !access.AllowsAccount(id) {
			return ErrInvalidScope
		}
		if _, ok := parentAccounts.items[id]; limited && !ok {
			return ErrInvalidScope
		}
	}
	for _, tag := range next.SourceTags {
		if !access.AllowsSourceTag(tag) || access.GrantedSourceTagsAll && !tagInUse(tagSnap, tag) {
			return ErrInvalidScope
		}
		if limited && !slices.Contains(parent.SourceAccess.SourceTags, tag) {
			return ErrInvalidScope
		}
	}
	return nil
}

func tagInUse(tagSnap map[string][]string, tag string) bool {
	for _, tags := range tagSnap {
		if slices.Contains(tags, tag) {
			return true
		}
	}
	return false
}

func containsModel(models []string, name string) bool {
	return slices.ContainsFunc(models, func(m string) bool { return modelkey.Equal(m, name) })
}

func narrows(old, next KeyAccess, personal string) bool {
	if old.BoundProject != next.BoundProject || next.NoProject != old.NoProject && next.NoProject != NoProjectReject {
		return false
	}
	for _, project := range next.Projects {
		if !old.allowsProject(project, personal) {
			return false
		}
	}
	if !old.ModelAccess.unlimited() {
		if next.ModelAccess.unlimited() || slices.ContainsFunc(next.ModelAccess.Models, func(m string) bool { return !containsModel(old.ModelAccess.Models, m) }) {
			return false
		}
	}
	if !old.SourceAccess.unlimited() {
		if next.SourceAccess.unlimited() || !subset(next.SourceAccess.SourceTags, old.SourceAccess.SourceTags) || !subset(next.SourceAccess.Accounts, old.SourceAccess.Accounts) {
			return false
		}
	}
	if old.ExpiresAt != nil && (next.ExpiresAt == nil || next.ExpiresAt.After(*old.ExpiresAt)) {
		return false
	}
	return networksNarrow(old.AllowedCIDRs, next.AllowedCIDRs)
}

func subset(inner, outer []string) bool {
	return !slices.ContainsFunc(inner, func(v string) bool { return !slices.Contains(outer, v) })
}

func networksNarrow(old, next []string) bool {
	if len(old) == 0 {
		return true
	}
	outer, oerr := parseNetworks(old)
	inner, ierr := parseNetworks(next)
	if oerr != nil || ierr != nil || len(inner) == 0 {
		return false
	}
	return !slices.ContainsFunc(inner, func(p netip.Prefix) bool {
		return !slices.ContainsFunc(outer, func(q netip.Prefix) bool { return q.Bits() <= p.Bits() && q.Contains(p.Addr()) })
	})
}

func (s *Store) AdjustKeyAccess(ownerID, keyID string, change func(*KeyAccess), catalog KeyCatalog, actor AuditActor, now time.Time) (KeyMeta, error) {
	return s.changeKeyAccess("adjust_key", ownerID, keyID, change, catalog, actor, now, false)
}

func (s *Store) NarrowKeyAccess(ownerID, keyID string, change func(*KeyAccess), catalog KeyCatalog, actor AuditActor, now time.Time) (KeyMeta, error) {
	return s.changeKeyAccess("narrow_key", ownerID, keyID, change, catalog, actor, now, true)
}

func (s *Store) changeKeyAccess(op, ownerID, keyID string, change func(*KeyAccess), catalog KeyCatalog, actor AuditActor, now time.Time, narrowOnly bool) (KeyMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, owner, err := s.activeKeyLocked(ownerID, keyID)
	if err != nil {
		return KeyMeta{}, err
	}
	next := cur.clone()
	change(&next.KeyAccess)
	access, err := normalizeKeyAccess(next.KeyAccess)
	if err != nil {
		return KeyMeta{}, err
	}
	if (access.BoundProject == "") != (cur.BoundProject == "") {
		return KeyMeta{}, fmt.Errorf("%w: a key cannot change between one bound project and a project list", ErrInvalidKeyAccess)
	}
	if access.expired(now) && (cur.ExpiresAt == nil || !access.ExpiresAt.Equal(*cur.ExpiresAt)) {
		return KeyMeta{}, ErrInvalidExpiry
	}
	if err := s.checkKeyScopeLocked(owner, s.keys[cur.ParentID], &cur.KeyAccess, access, catalog); err != nil {
		return KeyMeta{}, err
	}
	if narrowOnly && !narrows(cur.KeyAccess, access, PersonalProjectName(owner.Username)) {
		return KeyMeta{}, ErrKeyWidened
	}
	if cur.expired(now) && !access.expired(now) {
		if err := s.checkKeyLimitsLocked(ownerID, s.keys[cur.ParentID], now); err != nil {
			return KeyMeta{}, err
		}
	}
	next.KeyAccess = access
	return s.commitKeyLocked(op, next, actor, now)
}

func (s *Store) activeKeyLocked(ownerID, keyID string) (*storedKey, *User, error) {
	k, ok := s.keys[keyID]
	if !ok || k.OwnerID != ownerID {
		return nil, nil, ErrKeyNotFound
	}
	owner, ok := s.users[ownerID]
	if !ok || owner.Status != UserActive || k.Status != KeyActive {
		return nil, nil, ErrKeyNotActive
	}
	return k, owner, nil
}

func (s *Store) RotateKey(ownerID, keyID string, actor AuditActor, now time.Time) (plaintext string, meta KeyMeta, err error) {
	plaintext, err = newKeySecret()
	if err != nil {
		return "", KeyMeta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _, err := s.activeKeyLocked(ownerID, keyID)
	if err != nil {
		return "", KeyMeta{}, err
	}
	next := cur.clone()
	next.setSecret(plaintext)
	meta, err = s.commitKeyLocked("rotate_key", next, actor, now)
	if err != nil {
		return "", KeyMeta{}, err
	}
	return plaintext, meta, nil
}

func (s *Store) DisableKey(ownerID, keyID string, actor AuditActor, now time.Time) (KeyMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.keys[keyID]
	if !ok || cur.OwnerID != ownerID {
		return KeyMeta{}, ErrKeyNotFound
	}
	if cur.Status != KeyDisabled {
		if err := s.commitLocked(auditEvent{At: now.UTC(), Op: "disable_key", Actor: actor, DisableKeyID: keyID}, false); err != nil {
			return KeyMeta{}, err
		}
	}
	return s.keys[keyID].KeyMeta.clone(), nil
}

func (s *Store) GetKey(keyID string) (KeyMeta, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.keys[keyID]
	if !ok {
		return KeyMeta{}, false
	}
	return k.KeyMeta.clone(), true
}

func (s *Store) GetUserKey(ownerID, keyID string) (KeyMeta, bool) {
	k, ok := s.GetKey(keyID)
	if !ok || k.OwnerID != ownerID {
		return KeyMeta{}, false
	}
	return k, true
}

func (s *Store) ListKeys(includeArchived bool) []KeyMeta {
	return s.listKeys(func(k *storedKey) bool { return includeArchived || k.Status == KeyActive })
}

func (s *Store) ListUserKeys(ownerID string, includeArchived bool) []KeyMeta {
	return s.listKeys(func(k *storedKey) bool {
		return k.OwnerID == ownerID && (includeArchived || k.Status == KeyActive)
	})
}

func (s *Store) listKeys(keep func(*storedKey) bool) []KeyMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]KeyMeta, 0)
	for _, k := range s.keys {
		if keep(k) {
			out = append(out, k.KeyMeta.clone())
		}
	}
	slices.SortFunc(out, func(a, b KeyMeta) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
