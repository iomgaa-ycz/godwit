package account

import "slices"

type SourceTags struct {
	Generation uint64
	ByAccount  map[string][]string
}

func (t *Table) SourceTags() SourceTags {
	if s := t.sourceTags.Load(); s != nil {
		return *s
	}
	return SourceTags{}
}

func (t *Table) publishSourceTags() {
	next := &SourceTags{Generation: t.SourceTags().Generation + 1, ByAccount: make(map[string][]string, len(t.entries))}
	for _, e := range t.entries {
		if !e.acct.Template {
			next.ByAccount[e.acct.ID] = slices.Clone(e.acct.SourceTags)
		}
	}
	t.sourceTags.Store(next)
}
