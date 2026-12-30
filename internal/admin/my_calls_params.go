package admin

import "github.com/iomgaa-ycz/godwit/internal/ledgerapi"

var (
	myDimensions = []string{"project", "declared_project", "model", "key_id", "policy", "policy_source", "outcome", "code", "category"}
	mySortValues = []string{"start", "end", "duration", "attempts", "status", "project", "model", "usage", ledgerapi.SortListCost}
)

func myCallFilterParams(segments []string) []queryParam {
	out := textParams("period", "start_time", "end_time", "call_id", "project", "declared_project", "key_id", "session", "call_kind", "protocol", "ingress", "policy", "model", "candidate_model", "code")
	out = append(out,
		spec("policy_source", queryEnum, policySourceValues...), spec("deadline_source", queryEnum, deadlineSources...),
		spec("outcome", queryEnum, outcomeValues...), spec("reason", queryEnum, reasonValues...), spec("stop", queryEnum, stopValues...),
		spec("category", queryEnum, categoryValues...), spec("mark", queryEnum, markValues...), spec("admission", queryEnum, admissionValues...),
		spec("segment", queryEnum, segments...), ranged("status", 100, 599), ranged("upstream_status", 100, 599))
	return append(out, boolParams("stream", "cache_hit", "direct_key", "queued", "waited", "failed", "switched", "code_missing", "cost_missing", "list_unpriced")...)
}

func myCallListParams() []queryParam {
	return append(myCallFilterParams(segmentValues),
		spec("phase", queryEnum, phaseValues...), spec("measure", queryString), spec("sort_by", queryEnum, mySortValues...),
		spec("order", queryEnum, "asc", "desc"), minimum("offset", 0), ranged("limit", 1, 500))
}

func myCallStatsParams() []queryParam {
	return append(myCallFilterParams(segmentValues[:len(segmentValues)-1]), spec("dimension", queryEnum, myDimensions...))
}
