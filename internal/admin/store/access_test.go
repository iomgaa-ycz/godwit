package store

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"
)

var testTags = map[string][]string{
	"std-1":  {"standard"},
	"std-2":  {"standard"},
	"vip-1":  {"vip"},
	"both-1": {"vip", "standard"},
	"bare-1": nil,
}

func tagAccess(tags ...string) *SourceAccess { return &SourceAccess{SourceTags: tags} }

func accountAccess(ids ...string) *SourceAccess { return &SourceAccess{Accounts: ids} }

func modelAccess(names ...string) *ModelAccess { return &ModelAccess{Models: names} }

func keysOf(m map[string]struct{}) []string { return slices.Sorted(maps.Keys(m)) }

func TestNormalizeSourceAccess(t *testing.T) {
	t.Parallel()
	if got, err := NormalizeSourceAccess(nil); got != nil || err != nil {
		t.Fatalf("unset became %+v %v", got, err)
	}
	got, err := NormalizeSourceAccess(&SourceAccess{})
	if err != nil || !reflect.DeepEqual(got, &SourceAccess{SourceTags: []string{}, Accounts: []string{}}) {
		t.Fatalf("explicit empty = %+v %v", got, err)
	}
	got, err = NormalizeSourceAccess(&SourceAccess{SourceTags: []string{"vip", "standard"}, Accounts: []string{"b", "a", "b"}})
	if err != nil || !reflect.DeepEqual(got, &SourceAccess{SourceTags: []string{"standard", "vip"}, Accounts: []string{"a", "b"}}) {
		t.Fatalf("canonical = %+v %v", got, err)
	}
	if got, err = NormalizeSourceAccess(&SourceAccess{All: true}); err != nil || !got.All {
		t.Fatalf("all = %+v %v", got, err)
	}
	for name, bad := range map[string]*SourceAccess{
		"all with tags":     {All: true, SourceTags: []string{"vip"}},
		"all with accounts": {All: true, Accounts: []string{"a"}},
		"duplicate tag":     tagAccess("vip", "vip"),
		"upper-case tag":    tagAccess("Vip"),
		"empty tag":         tagAccess(""),
		"padded tag":        tagAccess(" vip"),
		"empty account":     accountAccess(""),
		"padded account":    accountAccess("a "),
	} {
		if _, err := NormalizeSourceAccess(bad); !errors.Is(err, ErrInvalidSourceAccess) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestNormalizeModelAccess(t *testing.T) {
	t.Parallel()
	if got, err := NormalizeModelAccess(nil); got != nil || err != nil {
		t.Fatalf("unset became %+v %v", got, err)
	}
	if got, err := NormalizeModelAccess(&ModelAccess{}); err != nil || got.All || got.Models == nil || len(got.Models) != 0 {
		t.Fatalf("explicit empty = %+v %v", got, err)
	}
	got, err := NormalizeModelAccess(modelAccess("model-b", " Model-A", "model-a"))
	if err != nil || !slices.Equal(got.Models, []string{"Model-A", "model-b"}) {
		t.Fatalf("canonical = %+v %v", got, err)
	}
	for _, bad := range []*ModelAccess{{All: true, Models: []string{"m"}}, modelAccess(" ")} {
		if _, err := NormalizeModelAccess(bad); !errors.Is(err, ErrInvalidModelAccess) {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
}

func TestEffectiveAccessTruthTable(t *testing.T) {
	t.Parallel()
	group := func(source *SourceAccess, model *ModelAccess) *Group {
		settings, err := normalizeGroupSettings(GroupSettings{Name: "g", SourceAccess: source, ModelAccess: model})
		if err != nil {
			t.Fatal(err)
		}
		return &Group{GroupSettings: settings}
	}
	std, open := group(tagAccess("standard"), modelAccess("model-a")), group(&SourceAccess{All: true}, nil)
	member, admin := User{Role: RoleMember}, User{Role: RoleAdmin}
	with := func(u User, change func(*User)) User { change(&u); return u }
	type grant struct {
		all   bool
		names []string
	}
	none, all := grant{names: nil}, grant{all: true}
	for name, tc := range map[string]struct {
		user                   User
		groups                 []*Group
		accounts, models, tags grant
	}{
		"admin":                {user: admin, accounts: all, models: all, tags: all},
		"admin ignores groups": {user: admin, groups: []*Group{std}, accounts: all, models: all, tags: all},
		"admin restricted": {
			user: with(admin, func(u *User) {
				u.RestrictSources, u.RestrictModels = tagAccess("vip"), modelAccess("model-b")
			}),
			accounts: grant{names: []string{"both-1", "vip-1"}}, models: grant{names: []string{"model-b"}}, tags: all,
		},
		"admin restricted to nothing": {
			user: with(admin, func(u *User) {
				u.RestrictSources, u.RestrictModels = &SourceAccess{}, &ModelAccess{}
			}),
			accounts: none, models: none, tags: all,
		},
		"admin restricted to all": {
			user: with(admin, func(u *User) {
				u.RestrictSources, u.RestrictModels = &SourceAccess{All: true}, &ModelAccess{All: true}
			}),
			accounts: all, models: all, tags: all,
		},
		"member without groups":            {user: member, accounts: none, models: none, tags: none},
		"member in a default group":        {user: member, groups: []*Group{group(nil, nil)}, accounts: none, models: all, tags: none},
		"member in a group without models": {user: member, groups: []*Group{group(nil, &ModelAccess{})}, accounts: none, models: none, tags: none},
		"member by tag": {
			user: member, groups: []*Group{std},
			accounts: grant{names: []string{"both-1", "std-1", "std-2"}}, models: grant{names: []string{"model-a"}}, tags: grant{names: []string{"standard"}},
		},
		"member union of groups and extras": {
			user: with(member, func(u *User) {
				u.ExtraSources, u.ExtraModels = &SourceAccess{SourceTags: []string{"vip"}, Accounts: []string{"bare-1"}}, modelAccess("model-c")
			}),
			groups:   []*Group{std, group(accountAccess("std-1"), modelAccess("MODEL-A", "model-b"))},
			accounts: grant{names: []string{"bare-1", "both-1", "std-1", "std-2", "vip-1"}},
			models:   grant{names: []string{"MODEL-A", "model-b", "model-c"}},
			tags:     grant{names: []string{"standard", "vip"}},
		},
		"member with only extras": {
			user: with(member, func(u *User) {
				u.ExtraSources, u.ExtraModels = accountAccess("vip-1"), modelAccess("model-c")
			}),
			accounts: grant{names: []string{"vip-1"}}, models: grant{names: []string{"model-c"}}, tags: none,
		},
		"member with extra all": {
			user: with(member, func(u *User) {
				u.ExtraSources, u.ExtraModels = &SourceAccess{All: true}, &ModelAccess{All: true}
			}),
			accounts: all, models: all, tags: all,
		},
		"member any group all": {user: member, groups: []*Group{std, open}, accounts: all, models: all, tags: all},
		"member all then restricted": {
			user: with(member, func(u *User) {
				u.RestrictSources, u.RestrictModels = tagAccess("standard"), modelAccess("Model-A")
			}),
			groups:   []*Group{open},
			accounts: grant{names: []string{"both-1", "std-1", "std-2"}}, models: grant{names: []string{"Model-A"}}, tags: all,
		},
		"member restricted by account keeps granted tags": {
			user:   with(member, func(u *User) { u.RestrictSources = accountAccess("both-1", "vip-1") }),
			groups: []*Group{std}, accounts: grant{names: []string{"both-1"}}, models: grant{names: []string{"model-a"}}, tags: grant{names: []string{"standard"}},
		},
		"member restricted to a tag never granted": {
			user:   with(member, func(u *User) { u.RestrictSources = tagAccess("vip") }),
			groups: []*Group{std}, accounts: grant{names: []string{"both-1"}}, models: grant{names: []string{"model-a"}}, tags: none,
		},
	} {
		got := effectiveAccess(&tc.user, tc.groups, testTags)
		if got.AccountsAll != tc.accounts.all || !slices.Equal(keysOf(got.Accounts), tc.accounts.names) {
			t.Errorf("%s: accounts %v %v", name, got.AccountsAll, keysOf(got.Accounts))
		}
		if got.ModelsAll != tc.models.all || !slices.Equal(keysOf(got.Models), tc.models.names) {
			t.Errorf("%s: models %v %v", name, got.ModelsAll, keysOf(got.Models))
		}
		if got.GrantedSourceTagsAll != tc.tags.all || !slices.Equal(keysOf(got.GrantedSourceTags), tc.tags.names) {
			t.Errorf("%s: tags %v %v", name, got.GrantedSourceTagsAll, keysOf(got.GrantedSourceTags))
		}
	}
}

func TestMatchedSourceTagsBoundaries(t *testing.T) {
	t.Parallel()
	dual := testTags["both-1"]
	group := &Group{GroupSettings: GroupSettings{SourceAccess: tagAccess("standard")}}
	everything := &Group{GroupSettings: GroupSettings{SourceAccess: &SourceAccess{All: true}}}
	for name, tc := range map[string]struct {
		user    User
		groups  []*Group
		account string
		want    []string
	}{
		"admin sees all tags":            {user: User{Role: RoleAdmin}, account: "both-1", want: []string{"standard", "vip"}},
		"all:true sees all tags":         {user: User{Role: RoleMember}, groups: []*Group{group, everything}, account: "both-1", want: []string{"standard", "vip"}},
		"all:true kept by restrict":      {user: User{Role: RoleMember, RestrictSources: tagAccess("standard")}, groups: []*Group{everything}, account: "both-1", want: []string{"standard", "vip"}},
		"all:true excluded by restrict":  {user: User{Role: RoleMember, RestrictSources: tagAccess("standard")}, groups: []*Group{everything}, account: "vip-1", want: []string{}},
		"account grant only":             {user: User{Role: RoleMember, ExtraSources: accountAccess("both-1")}, account: "both-1", want: []string{}},
		"tag grant shows the granted":    {user: User{Role: RoleMember}, groups: []*Group{group}, account: "both-1", want: []string{"standard"}},
		"account and tag grant":          {user: User{Role: RoleMember, ExtraSources: accountAccess("both-1")}, groups: []*Group{group}, account: "both-1", want: []string{"standard"}},
		"tag grant with restricted tags": {user: User{Role: RoleMember, ExtraSources: tagAccess("vip"), RestrictSources: tagAccess("vip")}, groups: []*Group{group}, account: "both-1", want: []string{"vip"}},
		"not granted at all":             {user: User{Role: RoleMember}, groups: []*Group{group}, account: "vip-1", want: []string{}},
	} {
		got := MatchedSourceTags(tc.account, testTags[tc.account], effectiveAccess(&tc.user, tc.groups, testTags))
		if got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %#v, want %v", name, got, tc.want)
		}
	}
	if !slices.Equal(dual, []string{"vip", "standard"}) {
		t.Fatalf("the caller's tags were reordered: %v", dual)
	}
}

func TestRedactKeyForMember(t *testing.T) {
	t.Parallel()
	key := KeyMeta{ID: "key_1", KeyAccess: KeyAccess{
		ModelAccess:  modelAccess("Model-A", "model-b"),
		SourceAccess: &SourceAccess{SourceTags: []string{"standard", "vip"}, Accounts: []string{"std-1", "vip-1"}},
	}}
	before := key.clone()
	member := User{Role: RoleMember, ExtraSources: tagAccess("standard"), ExtraModels: modelAccess("model-a")}
	got, revoked := RedactKeyForMember(key, effectiveAccess(&member, nil, testTags))
	if !revoked || !slices.Equal(got.ModelAccess.Models, []string{"Model-A"}) ||
		!slices.Equal(got.SourceAccess.SourceTags, []string{"standard"}) || !slices.Equal(got.SourceAccess.Accounts, []string{"std-1"}) {
		t.Fatalf("redacted %+v %+v revoked=%v", got.ModelAccess, got.SourceAccess, revoked)
	}
	if !reflect.DeepEqual(key, before) {
		t.Fatalf("the stored key was changed: %+v", key)
	}
	bare := User{Role: RoleMember}
	got, revoked = RedactKeyForMember(key, effectiveAccess(&bare, nil, testTags))
	if !revoked || got.ModelAccess == nil || len(got.ModelAccess.Models) != 0 || got.SourceAccess == nil || got.SourceAccess.All || len(got.SourceAccess.Accounts)+len(got.SourceAccess.SourceTags) != 0 {
		t.Fatalf("fully revoked key %+v revoked=%v", got, revoked)
	}
	admin := User{Role: RoleAdmin}
	if got, revoked = RedactKeyForMember(key, effectiveAccess(&admin, nil, testTags)); revoked || !reflect.DeepEqual(got, key) {
		t.Fatalf("unrestricted owner got %+v revoked=%v", got, revoked)
	}
	admin.RestrictSources = accountAccess("std-1", "std-2")
	if got, revoked = RedactKeyForMember(key, effectiveAccess(&admin, nil, testTags)); !revoked || !slices.Equal(got.SourceAccess.SourceTags, []string{"standard"}) {
		t.Fatalf("a tag on no visible account is still shown: %+v revoked=%v", got.SourceAccess, revoked)
	}
	if got, revoked = RedactKeyForMember(KeyMeta{ID: "key_2"}, effectiveAccess(&bare, nil, testTags)); revoked || got.ModelAccess != nil || got.SourceAccess != nil {
		t.Fatalf("a key without limits became %+v revoked=%v", got, revoked)
	}
}
