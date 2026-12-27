package engine

import (
	"net/http"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func callerHeaders(up http.Header, all bool) http.Header {
	out := make(http.Header)
	for k, vs := range contract.ResponseHeaders(up) {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(k)), "x-godwit-") || (!all && !handedOnByDefault(k)) {
			continue
		}
		for _, v := range vs {
			out.Add(k, v)
		}
	}
	return out
}

func handedOnByDefault(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "retry-after" || n == "request-id" || strings.HasSuffix(n, "-request-id")
}

const (
	headerCallID        = "X-Godwit-Call-Id"
	headerPolicy        = "X-Godwit-Policy"
	headerModel         = "X-Godwit-Model"
	headerUpstreamModel = "X-Godwit-Upstream-Model"
	headerAccount       = "X-Godwit-Account"
	headerOutcome       = "X-Godwit-Outcome"
	headerProject       = "X-Godwit-Project"
)

func (c *run) responseHeaders(up http.Header, at *attempt, outcome contract.OutcomeKind) http.Header {
	h := callerHeaders(up, c.opts.ForwardAllHeaders)

	for _, name := range []string{headerCallID, headerPolicy, headerModel, headerUpstreamModel, headerAccount, headerOutcome, headerProject} {
		h[name] = nil
	}
	h.Set(headerCallID, c.id)
	if c.own.policyName != "" {
		h.Set(headerPolicy, c.own.policyName)
	}
	if c.project != "" {
		h.Set(headerProject, c.project)
	}
	if at != nil {
		h.Set(headerModel, at.candidateModel)
		h.Set(headerUpstreamModel, at.model)
		if c.opts.ExposeAccountHeader && !c.direct() {
			h.Set(headerAccount, at.acct.ID)
		}
	}
	if outcome != "" {
		h.Set(headerOutcome, string(outcome))
	}
	return h
}
