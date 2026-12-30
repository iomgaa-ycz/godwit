package admin

import (
	"regexp"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

var callIDPattern = regexp.MustCompile(`^[0-9]{1,32}$`)

func spec(name string, kind queryKind, enum ...string) queryParam {
	return queryParam{Name: name, Kind: kind, Enum: enum}
}

func ranged(name string, low, high int64) queryParam {
	return queryParam{Name: name, Kind: queryInteger, Min: &low, Max: &high}
}

func minimum(name string, low int64) queryParam {
	return queryParam{Name: name, Kind: queryInteger, Min: &low}
}

func textParams(names ...string) []queryParam {
	out := make([]queryParam, len(names))
	for i, name := range names {
		out[i] = spec(name, queryString)
	}
	return out
}

func boolParams(names ...string) []queryParam {
	out := make([]queryParam, len(names))
	for i, name := range names {
		out[i] = spec(name, queryBool)
	}
	return out
}

var (
	outcomeValues      = []string{"success", "request_rejected", "refused", "result_invalid", "exhausted", "deadline_exceeded", "stalled", "internal_error", "canceled"}
	reasonValues       = []string{"retry_exhausted", "no_sources"}
	stopValues         = []string{"answered", "cache_hit", "refused", "final_failure", "failure_limit", "retry_budget", "round_limit", "admission_full", "adapter_full", "wait_too_long", "no_candidates", "unsupported", "deadline", "stalled", "caller_gone", "internal_error"}
	categoryValues     = []string{"transient", "source_dead", "request_rejected", "result_invalid"}
	markValues         = []string{"pushback", "unreached", "skip_adapter", "empty_reply", "refused"}
	admissionValues    = []string{"immediate", "queued", "rpm", "none"}
	skipReasonValues   = []string{"cooling", "model_cooling", "credential_locked", "breaker_open", "breaker_probing", "adapter_skipped", "adapter_missing", "adapter_failed", "translator_missing", "queue_full", "queue_wait", "rpm", "removed", "unusable", "breaker_gate"}
	policySourceValues = []string{"header", "model", "standard", "project"}
	deadlineSources    = []string{"header", "policy", "kind", "project"}
	segmentValues      = []string{"first_try", "recovered", "not_recovered", "other", "undetermined", "running"}
	phaseValues        = []string{"queued", "waiting", "attempting", "in_flight"}
	sortValues         = []string{"start", "end", "duration", "attempts", "status", "project", "model", "usage", ledgerapi.SortCost, ledgerapi.SortListCost}
	pricingValues      = []string{pricingapi.StatusPriced, pricingapi.StatusUnpriced, pricingapi.StatusNoUsage, pricingapi.StatusExempt}
	runningSorts       = []string{"start", "duration", "attempts", "project", "model"}
	impactValues       = []string{ledgerapi.ImpactAbsorbed, ledgerapi.ImpactWaited, ledgerapi.ImpactUnsaved, ledgerapi.ImpactOther, ledgerapi.ImpactMoved, ledgerapi.ImpactStillWaiting}
)

func callFilterParams() []queryParam {
	out := textParams("call_id", "project", "declared_project", "key_id", "session", "call_kind", "protocol", "ingress", "policy", "account", "adapter", "code", "model", "candidate_model")
	out = append(out,
		spec("policy_source", queryEnum, policySourceValues...), spec("deadline_source", queryEnum, deadlineSources...),
		spec("outcome", queryEnum, outcomeValues...), spec("reason", queryEnum, reasonValues...), spec("stop", queryEnum, stopValues...),
		spec("category", queryEnum, categoryValues...), spec("mark", queryEnum, markValues...), spec("admission", queryEnum, admissionValues...),
		spec("skip_reason", queryEnum, skipReasonValues...), spec("segment", queryEnum, segmentValues...), spec("phase", queryEnum, phaseValues...),
		ranged("status", 100, 599), ranged("upstream_status", 100, 599), spec("event", queryString), spec("event_impact", queryEnum, impactValues...), spec("pricing_status", queryEnum, pricingValues...))
	return append(out, boolParams("stream", "cache_hit", "direct_key", "queued", "waited", "failed", "switched", "code_missing", "cost_missing", "list_unpriced")...)
}

func callListParams() []queryParam {
	out := append(callFilterParams(), textParams("period", "start_time", "end_time", "measure")...)
	return append(out, spec("sort_by", queryEnum, sortValues...), spec("order", queryEnum, "asc", "desc"), minimum("offset", 0), ranged("limit", 1, 500))
}

type callQuery struct {
	running bool
	window  timeWindow
	filter  ledgerapi.Filter
	phase   string
	sort    string
	desc    bool
	offset  int
	limit   int
	measure string
}

func projectFilter(q queryValues, name string) (value string, none bool) {
	text, _ := q.String(name)
	return text, text == "none"
}

func parseCallQuery(q queryValues, now time.Time, loc *time.Location) (callQuery, bool) {
	var out callQuery
	has := func(name string) bool { _, ok := q[name]; return ok }
	segment, _ := q.String("segment")
	out.running = segment == "running"
	out.phase, _ = q.String("phase")
	if (out.phase != "" && !out.running) || !filterValid(q) {
		return out, false
	}
	sortBy, hasSort := q.String("sort_by")
	if !hasSort {
		sortBy = "start"
	}
	out.sort, out.desc, out.measure = sortBy, q["order"] != "asc", q["measure"]
	if has("measure") != (sortBy == "usage") {
		return out, false
	}
	if out.running {
		if has("period") || has("start_time") || has("end_time") || !slices.Contains(runningSorts, sortBy) {
			return out, false
		}
	} else {
		var ok bool
		if out.window, ok = parseWindow(q, now, loc); !ok {
			return out, false
		}
		if segment != "" {
			out.filter.Segment = segment
		}
	}
	out.offset, out.limit = integerOr(q, "offset", 0), integerOr(q, "limit", 100)
	out.filter = fillFilter(out.filter, q)
	return out, true
}

func filterValid(q queryValues) bool {
	_, hasCode := q["code"]
	_, hasMissing := q["code_missing"]
	if hasCode && hasMissing {
		return false
	}
	_, hasImpact := q["event_impact"]
	if event, ok := q.String("event"); ok && (event == "none" && hasImpact || event != "none" && !validEventID(event)) {
		return false
	}
	id, ok := q.String("call_id")
	return !ok || callIDPattern.MatchString(id)
}

func integerOr(q queryValues, name string, fallback int) int {
	if n, ok := q.Integer(name); ok {
		return int(n)
	}
	return fallback
}

func fillFilter(f ledgerapi.Filter, q queryValues) ledgerapi.Filter {
	text := func(name string) string { return q[name] }
	flag := func(name string) *bool {
		v, ok := q.Bool(name)
		if !ok {
			return nil
		}
		return &v
	}
	f.Project, f.ProjectNone = projectFilter(q, "project")
	f.DeclaredProject, f.DeclaredProjectNone = projectFilter(q, "declared_project")
	if f.ProjectNone {
		f.Project = ""
	}
	if f.DeclaredProjectNone {
		f.DeclaredProject = ""
	}
	f.KeyID, f.Session, f.Model, f.Policy, f.CallID = text("key_id"), text("session"), text("model"), text("policy"), text("call_id")
	f.PolicySource, f.DeadlineSource = text("policy_source"), text("deadline_source")
	f.CallKind, f.Protocol, f.Ingress, f.Outcome, f.Reason, f.Code, f.Stop = text("call_kind"), text("protocol"), text("ingress"), text("outcome"), text("reason"), text("code"), text("stop")
	f.Account, f.Adapter, f.CandidateModel, f.Category, f.Mark, f.Admission, f.SkipReason = text("account"), text("adapter"), text("candidate_model"), text("category"), text("mark"), text("admission"), text("skip_reason")
	f.Status, f.UpstreamStatus = integerOr(q, "status", 0), integerOr(q, "upstream_status", 0)
	f.Stream, f.CacheHit, f.DirectKey, f.FailedAttempts, f.Switched = flag("stream"), flag("cache_hit"), flag("direct_key"), flag("failed"), flag("switched")
	f.CodeMissing, f.Queued, f.Waited = flag("code_missing"), flag("queued"), flag("waited")
	f.Event, f.EventImpact = text("event"), text("event_impact")
	f.PricingStatus, f.CostMissing, f.ListUnpriced = text("pricing_status"), flag("cost_missing"), flag("list_unpriced")
	return f
}
