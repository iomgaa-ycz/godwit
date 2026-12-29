package hook

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func runPre[T any](parts []Part[T], pre func(Part[T]) Verdict) (ran int, v Verdict) {
	for _, p := range parts {
		if v = pre(p); v.Kind != VerdictOK {
			return ran, v
		}
		ran++
	}
	return ran, Verdict{Kind: VerdictOK}
}

func runPost[T any](parts []Part[T], ran int, post func(Part[T])) {
	for i := ran - 1; i >= 0; i-- {
		post(parts[i])
	}
}

var errAuthBoth = errors.New("auth verdict sets both Caller and Reject")

var errAuthTags = errors.New("auth verdict gives a caller with invalid tags")

func (g *Guard) Authenticate(scope *CallScope, auths []Part[contract.Auth], env *contract.Envelope) (*contract.Caller, Verdict) {
	for _, a := range auths {
		site := Site{Method: AuthAuthenticate, PluginID: a.PluginID}
		var av contract.AuthVerdict
		err := g.Invoke(site, func() (e error) {
			av, e = a.Impl.Authenticate(scope.Ctx(), env)
			return site.wrap(e)
		})
		if err == nil {
			av.DeclaredProject = g.authField(a.PluginID, "DeclaredProject", av.DeclaredProject, av.Reject != nil && av.Caller == nil)
			av.KeyID = g.authField(a.PluginID, "KeyID", av.KeyID, av.Reject != nil && av.Caller == nil)
		}
		switch {
		case err != nil:
			return nil, g.Read(site, scope.Stop(), err)
		case av.Caller != nil && av.Reject != nil:
			return nil, g.internal(site, "broken auth verdict", errAuthBoth)
		case av.Caller != nil:
			if terr := contract.ValidateTags(av.Caller.Tags); terr != nil {
				return nil, g.internal(site, "invalid caller tags", fmt.Errorf("%w: %w", errAuthTags, terr))
			}
			return av.Caller, Verdict{
				Kind: VerdictOK, AuthPlugin: a.PluginID, KeyID: g.authField(a.PluginID, "Caller.KeyID", av.Caller.KeyID, true),
				AllowedAccounts: av.AllowedAccounts, AllowedModels: av.AllowedModels,
			}
		case av.Reject != nil:
			v := g.Refuse(site, av.Reject)
			v.AuthPlugin, v.DeclaredProject, v.KeyID = a.PluginID, av.DeclaredProject, av.KeyID
			return nil, v
		}
	}
	r := &contract.Reject{Status: http.StatusUnauthorized, Message: "unknown key"}
	return nil, Verdict{Kind: VerdictRefused, Reject: r, Err: r}
}

func rewriteChain[T any](g *Guard, stop func() Stop, method Method, parts []Part[T], body []byte,
	call func(T, []byte) ([]byte, error),
) ([]byte, Verdict) {
	for _, p := range parts {
		site := Site{Method: method, PluginID: p.PluginID}
		var out []byte
		err := g.Invoke(site, func() (e error) {
			out, e = call(p.Impl, body)
			return e
		})
		switch v := g.Read(site, stop(), err); v.Kind {
		case VerdictOK:
			body = out
		case VerdictFailOpen:
		default:
			return body, v
		}
	}
	return body, Verdict{Kind: VerdictOK}
}

func (g *Guard) RewriteRequest(scope *CallScope, parts []Part[contract.RequestRewriter], info contract.RequestInfo, body []byte) ([]byte, Verdict) {
	return rewriteChain(g, scope.Stop, RewriteRequest, parts, body,
		func(r contract.RequestRewriter, b []byte) ([]byte, error) {
			return r.RewriteRequest(scope.Ctx(), info, b)
		})
}

func (g *Guard) RewriteTry(a *AttemptScope, parts []Part[contract.TryRewriter], call *contract.Call, to contract.Target, body []byte) ([]byte, Verdict) {
	return rewriteChain(g, a.Stop, RewriteTry, parts, body,
		func(r contract.TryRewriter, b []byte) ([]byte, error) {
			return r.RewriteTry(a.Ctx(), call, to, b)
		})
}

func (g *Guard) Order(scope *CallScope, s Part[contract.Strategy], call *contract.Call, cands []contract.Candidate) []int {
	site := Site{Method: StrategyOrder, PluginID: s.PluginID}
	var order []int
	err := g.Invoke(site, func() (e error) {
		order, e = s.Impl.Order(scope.Ctx(), call, cands)
		return site.wrap(e)
	})
	if err == nil {
		if perr := contract.ValidatePermutation(len(cands), order); perr != nil {
			err = fmt.Errorf("strategy order: %w", perr)
		}
	}
	if err == nil {
		return order
	}

	g.Read(site, scope.Stop(), err)
	configured := make([]int, len(cands))
	for i := range configured {
		configured[i] = i
	}
	return configured
}

func (g *Guard) authField(plugin, field, value string, allowed bool) string {
	if value == "" {
		return ""
	}
	value = strings.ToValidUTF8(value, "�")
	if !allowed || utf8.RuneCountInString(value) > 512 {
		g.Count(Key{Slot: SlotAuth, PluginID: plugin, Event: "invalid_record_field"})
		g.log.Warn("auth record field ignored", "plugin", plugin, "field", field)
		return ""
	}
	return value
}
