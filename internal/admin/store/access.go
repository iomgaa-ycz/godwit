package store

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

var identifierRule = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type SourceAccess struct {
	All        bool     `json:"all"`
	SourceTags []string `json:"source_tags"`
	Accounts   []string `json:"accounts"`
}

type ModelAccess struct {
	All    bool     `json:"all"`
	Models []string `json:"models"`
}

func (a *SourceAccess) clone() *SourceAccess {
	if a == nil {
		return nil
	}
	return &SourceAccess{All: a.All, SourceTags: slices.Clone(a.SourceTags), Accounts: slices.Clone(a.Accounts)}
}

func (a *ModelAccess) clone() *ModelAccess {
	if a == nil {
		return nil
	}
	return &ModelAccess{All: a.All, Models: slices.Clone(a.Models)}
}

func (a *SourceAccess) unlimited() bool { return a == nil || a.All }

func (a *ModelAccess) unlimited() bool { return a == nil || a.All }

func NormalizeSourceAccess(in *SourceAccess) (*SourceAccess, error) {
	if in == nil {
		return nil, nil
	}
	if in.All && len(in.SourceTags)+len(in.Accounts) > 0 {
		return nil, fmt.Errorf("%w: all cannot be combined with source_tags or accounts", ErrInvalidSourceAccess)
	}
	out := &SourceAccess{All: in.All, SourceTags: sortedUnique(in.SourceTags), Accounts: sortedUnique(in.Accounts)}
	for _, tag := range out.SourceTags {
		if !identifierRule.MatchString(tag) {
			return nil, fmt.Errorf("%w: source tag %q", ErrInvalidSourceAccess, tag)
		}
	}
	if len(out.SourceTags) != len(in.SourceTags) {
		return nil, fmt.Errorf("%w: a source tag is listed twice", ErrInvalidSourceAccess)
	}
	for _, id := range out.Accounts {
		if id == "" || strings.TrimSpace(id) != id {
			return nil, fmt.Errorf("%w: account %q", ErrInvalidSourceAccess, id)
		}
	}
	return out, nil
}

func NormalizeModelAccess(in *ModelAccess) (*ModelAccess, error) {
	if in == nil {
		return nil, nil
	}
	if in.All && len(in.Models) > 0 {
		return nil, fmt.Errorf("%w: all cannot be combined with models", ErrInvalidModelAccess)
	}
	var models grantSet
	for _, name := range in.Models {
		if modelkey.Key(name) == "" {
			return nil, fmt.Errorf("%w: a model name is empty", ErrInvalidModelAccess)
		}
		models.addModel(name)
	}
	return &ModelAccess{All: in.All, Models: models.names()}, nil
}

func sortedUnique(in []string) []string {
	out := append([]string{}, in...)
	slices.Sort(out)
	return slices.Compact(out)
}

type grantSet struct {
	all   bool
	items map[string]string
}

func (g *grantSet) add(key, name string) {
	if g.items == nil {
		g.items = make(map[string]string)
	}
	if old, ok := g.items[key]; !ok || name < old {
		g.items[key] = name
	}
}

func (g *grantSet) addModel(name string) {
	name = strings.TrimSpace(name)
	g.add(modelkey.Key(name), name)
}

func (g *grantSet) addSources(a *SourceAccess, tagSnap map[string][]string) {
	if a == nil {
		return
	}
	g.all = g.all || a.All
	for _, id := range a.Accounts {
		g.add(id, id)
	}
	if len(a.SourceTags) == 0 {
		return
	}
	for id, tags := range tagSnap {
		if slices.ContainsFunc(tags, func(tag string) bool { return slices.Contains(a.SourceTags, tag) }) {
			g.add(id, id)
		}
	}
}

func (g *grantSet) addModels(a *ModelAccess) {
	if a == nil {
		return
	}
	g.all = g.all || a.All
	for _, name := range a.Models {
		g.addModel(name)
	}
}

func (g *grantSet) addTags(a *SourceAccess) {
	if a == nil {
		return
	}
	g.all = g.all || a.All
	for _, tag := range a.SourceTags {
		g.add(tag, tag)
	}
}

func (g grantSet) intersect(other grantSet) grantSet {
	if g.all {
		return other
	}
	if other.all {
		return g
	}
	var out grantSet
	for key, name := range g.items {
		if _, ok := other.items[key]; ok {
			out.add(key, name)
		}
	}
	return out
}

func (g grantSet) names() []string {
	return append([]string{}, slices.Sorted(maps.Values(g.items))...)
}

func (g grantSet) allowed() []string {
	if g.all {
		return nil
	}
	return g.names()
}

func (g grantSet) set() (bool, map[string]struct{}) {
	out := make(map[string]struct{}, len(g.items))
	if g.all {
		return true, out
	}
	for _, name := range g.items {
		out[name] = struct{}{}
	}
	return false, out
}

func resolveSources(a *SourceAccess, tagSnap map[string][]string) grantSet {
	var g grantSet
	g.addSources(a, tagSnap)
	return g
}

func resolveModels(a *ModelAccess) grantSet {
	var g grantSet
	g.addModels(a)
	return g
}

func userSources(u *User, groups []*Group, tagSnap map[string][]string) grantSet {
	var g grantSet
	if u.Role == RoleAdmin {
		g.all = true
	} else {
		for _, group := range groups {
			g.addSources(group.SourceAccess, tagSnap)
		}
		g.addSources(u.ExtraSources, tagSnap)
	}
	if u.RestrictSources != nil {
		g = g.intersect(resolveSources(u.RestrictSources, tagSnap))
	}
	return g
}

func userModels(u *User, groups []*Group) grantSet {
	var g grantSet
	if u.Role == RoleAdmin {
		g.all = true
	} else {
		for _, group := range groups {
			g.addModels(group.ModelAccess)
		}
		g.addModels(u.ExtraModels)
	}
	if u.RestrictModels != nil {
		g = g.intersect(resolveModels(u.RestrictModels))
	}
	return g
}

func userTags(u *User, groups []*Group) grantSet {
	var g grantSet
	if u.Role == RoleAdmin {
		g.all = true
		return g
	}
	for _, group := range groups {
		g.addTags(group.SourceAccess)
	}
	g.addTags(u.ExtraSources)
	if !g.all && u.RestrictSources != nil && len(u.RestrictSources.SourceTags) > 0 {
		var limit grantSet
		limit.addTags(u.RestrictSources)
		g = g.intersect(limit)
	}
	return g
}

type UserEffectiveAccess struct {
	AccountsAll          bool
	Accounts             map[string]struct{}
	ModelsAll            bool
	Models               map[string]struct{}
	GrantedSourceTagsAll bool
	GrantedSourceTags    map[string]struct{}

	VisibleSourceTags map[string]struct{}
}

func effectiveAccess(u *User, groups []*Group, tagSnap map[string][]string) UserEffectiveAccess {
	var out UserEffectiveAccess
	out.AccountsAll, out.Accounts = userSources(u, groups, tagSnap).set()
	out.ModelsAll, out.Models = userModels(u, groups).set()
	out.GrantedSourceTagsAll, out.GrantedSourceTags = userTags(u, groups).set()
	if out.GrantedSourceTagsAll && !out.AccountsAll {
		var visible grantSet
		visible.addTags(u.RestrictSources)
		for id := range out.Accounts {
			for _, tag := range tagSnap[id] {
				visible.add(tag, tag)
			}
		}
		_, out.VisibleSourceTags = visible.set()
	}
	return out
}

func (a UserEffectiveAccess) AllowsAccount(id string) bool {
	_, ok := a.Accounts[id]
	return a.AccountsAll || ok
}

func (a UserEffectiveAccess) AllowsModel(name string) bool {
	if a.ModelsAll {
		return true
	}
	if _, ok := a.Models[name]; ok {
		return true
	}
	for allowed := range a.Models {
		if modelkey.Equal(allowed, name) {
			return true
		}
	}
	return false
}

func (a UserEffectiveAccess) AllowsSourceTag(tag string) bool {
	if a.GrantedSourceTagsAll && a.AccountsAll {
		return true
	}
	set := a.GrantedSourceTags
	if a.GrantedSourceTagsAll {
		set = a.VisibleSourceTags
	}
	_, ok := set[tag]
	return ok
}

func MatchedSourceTags(accountID string, accountTags []string, userAccess UserEffectiveAccess) []string {
	if !userAccess.AllowsAccount(accountID) {
		return []string{}
	}
	tags := sortedUnique(accountTags)
	if userAccess.GrantedSourceTagsAll {
		return tags
	}
	return slices.DeleteFunc(tags, func(tag string) bool {
		_, ok := userAccess.GrantedSourceTags[tag]
		return !ok
	})
}

func RedactKeyForMember(k KeyMeta, userAccess UserEffectiveAccess) (redacted KeyMeta, hasRevokedEntries bool) {
	out := k.clone()
	keep := func(entries []string, allows func(string) bool) []string {
		n := len(entries)
		entries = slices.DeleteFunc(entries, func(entry string) bool { return !allows(entry) })
		hasRevokedEntries = hasRevokedEntries || len(entries) != n
		return entries
	}
	if out.ModelAccess != nil {
		out.ModelAccess.Models = keep(out.ModelAccess.Models, userAccess.AllowsModel)
	}
	if out.SourceAccess != nil {
		out.SourceAccess.SourceTags = keep(out.SourceAccess.SourceTags, userAccess.AllowsSourceTag)
		out.SourceAccess.Accounts = keep(out.SourceAccess.Accounts, userAccess.AllowsAccount)
	}
	return out, hasRevokedEntries
}
