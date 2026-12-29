package admin

import (
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

type memberScope struct {
	access store.UserEffectiveAccess
	tags   map[string][]string
}

func (h *Handler) memberScope(who principal) memberScope {
	tags := h.sourceTags()
	access, err := h.store.ResolveUserEffectiveAccess(who.user.ID, tags)
	if err != nil {
		return memberScope{}
	}
	return memberScope{access: access, tags: tags}
}

func (s memberScope) sees(account string) bool {
	_, shared := s.tags[account]
	return shared && s.access.AllowsAccount(account)
}

func (s memberScope) account(id *string) *string {
	if id == nil || !s.sees(*id) {
		return nil
	}
	return id
}

func (s memberScope) models(names []string) []string {
	out := []string{}
	for _, name := range names {
		if s.access.AllowsModel(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
