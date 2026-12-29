package authapi

const AccountSourceTagsService = "accounts.source_tags"

type AccountSourceTagsSnapshot struct {
	Generation uint64
	ByAccount  map[string][]string
}

type AccountSourceTags interface {
	AccountSourceTags() AccountSourceTagsSnapshot
}
