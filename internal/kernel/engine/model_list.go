package engine

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const (
	chatCompletionsPath = "/v1/chat/completions"
	modelsListPath      = "/v1/models"
	modelsListPrefix    = "/v1/models/"
)

var errModelListMethod = &contract.Reject{
	Status:  http.StatusMethodNotAllowed,
	Code:    "method_not_allowed",
	Message: "the model list is read with GET",
}

type modelObject struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type modelListAnswer struct {
	Object  string        `json:"object"`
	Data    []modelObject `json:"data"`
	HasMore bool          `json:"has_more"`
	FirstID string        `json:"first_id,omitempty"`
	LastID  string        `json:"last_id,omitempty"`
}

func (e *Engine) ServeModelList(w http.ResponseWriter, r *http.Request) {
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := *e.opts.Load()
	e.publishMu.RUnlock()
	defer release()

	in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: chatCompletionsPath})
	if !ok {
		http.NotFound(w, r)
		return
	}

	scope := hook.NewCallScope(r.Context(), time.Time{})
	defer scope.End()

	recvSite := hook.Site{Method: hook.IngressReceive, PluginID: in.PluginID}
	env, err := hook.Do(e.g, recvSite, func() (contract.Envelope, error) { return in.Impl.Receive(scope.Ctx(), r) }) //nolint:contextcheck
	if err != nil {
		stop := hook.Stop{}
		if r.Context().Err() != nil {
			stop.Call = contract.StopCallerGone
		}
		e.refuseModelList(w, scope, in, verdictOutcome(e.g.Read(recvSite, stop, err))) //nolint:contextcheck
		return
	}
	upstreamKey := env.UpstreamKey
	env.UpstreamKey = contract.Credential{}
	env.Header = contract.EnvelopeHeader(env.Header)
	direct := !upstreamKey.IsZero()

	if !direct && hasHeader(env.Header, contract.HeaderDirectKey) {
		e.count(EventDirectKeyFlagWithoutKey)
		e.refuseModelList(w, scope, in, errDirectKeyMissing.Outcome()) //nolint:contextcheck
		return
	}

	caller, v := e.g.Authenticate(scope, set.Auth(), &env) //nolint:contextcheck
	if v.Kind != hook.VerdictOK {
		e.refuseModelList(w, scope, in, verdictOutcome(v)) //nolint:contextcheck
		return
	}

	if direct {
		switch {
		case !opts.AllowDirectKeys:
			e.refuseModelList(w, scope, in, errDirectKeyOff.Outcome()) //nolint:contextcheck
			return
		case !caller.DirectKey:
			e.refuseModelList(w, scope, in, errDirectKeyDenied.Outcome()) //nolint:contextcheck
			return
		}
	}

	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		e.refuseModelList(w, scope, in, errModelListMethod.Outcome()) //nolint:contextcheck
		return
	}

	protoSite := hook.Site{Method: hook.IngressOther, PluginID: in.PluginID}
	chatProto, err := hook.Do(e.g, protoSite, func() (string, error) { return in.Impl.Protocol(), nil })
	if v := e.g.Read(protoSite, scope.Stop(), err); v.Kind != hook.VerdictOK {
		e.refuseModelList(w, scope, in, verdictOutcome(v)) //nolint:contextcheck
		return
	}

	models := e.routableModels(set, opts, newAccess(opts.project(caller), v), chatProto, direct)
	id, single := strings.CutPrefix(r.URL.Path, modelsListPrefix)
	if !single {
		e.serveModelListAnswer(w, models)
		return
	}
	for _, m := range models {
		if modelkey.Key(id) == m.key {
			e.serveModelObject(w, m)
			return
		}
	}
	name := redact.Text(id, 256)
	e.refuseModelList(w, scope, in, (&contract.Reject{ //nolint:contextcheck
		Status:  http.StatusNotFound,
		Code:    EventModelNotFound,
		Message: `model "` + name + `" is not served by this gateway`,
	}).Outcome())
}

func (e *Engine) refuseModelList(w http.ResponseWriter, scope *hook.CallScope, in hook.Part[contract.Ingress], o contract.Outcome) {
	e.count(EventModelListRefused)
	wr := e.g.NewWriter(scope, in, w, nil, nil, nil)
	wr.Fail(o, http.Header{})
}

func verdictOutcome(v hook.Verdict) contract.Outcome {
	if o, ok := v.Outcome(); ok {
		return o
	}
	return contract.Outcome{Kind: contract.OutcomeInternal}
}

func (e *Engine) serveModelListAnswer(w http.ResponseWriter, models []routableModel) {
	e.count(EventModelListServed)
	answer := modelListAnswer{Object: "list", Data: make([]modelObject, 0, len(models)), HasMore: false}
	for _, m := range models {
		answer.Data = append(answer.Data, m.object())
	}
	if len(answer.Data) > 0 {
		answer.FirstID = answer.Data[0].ID
		answer.LastID = answer.Data[len(answer.Data)-1].ID
	}
	w.Header().Set("Content-Type", "application/json")
	body, err := json.Marshal(answer)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (e *Engine) serveModelObject(w http.ResponseWriter, m routableModel) {
	e.count(EventModelListServed)
	w.Header().Set("Content-Type", "application/json")
	body, err := json.Marshal(m.object())
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

type routableModel struct {
	key      string
	spelling string
	owner    string
}

func (m routableModel) object() modelObject {
	return modelObject{ID: m.spelling, Object: "model", Created: 0, OwnedBy: "godwit"}
}

func (e *Engine) routableModels(set *pluginrt.Set, opts Options, allowed access, chatProto string, direct bool) []routableModel {
	proj := allowed.proj
	accounts := e.accounts.ServedAccounts()
	reachable := make(map[string]bool, len(accounts))
	protos := set.UpstreamProtocols()
	for _, a := range accounts {
		reachable[a.ID] = chatReachable(set, protos, chatProto, a.Adapter)
	}
	var out []routableModel
	if direct {
		seen := map[string]struct{}{}
		for _, a := range accounts {
			if !a.Template {
				continue
			}
			for _, name := range a.Configured {
				key := modelkey.Key(name)
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				if _, _, _, rejection := selectPolicy(opts, proj, name, ""); rejection != nil || !allowed.allowsModel(name) {
					continue
				}
				if reachable[a.ID] {
					out = append(out, routableModel{key: key, spelling: name})
				}
			}
		}
		return sortModels(out)
	}

	hand := map[string]routableModel{}
	auto := map[string]routableModel{}
	for _, a := range accounts {
		if a.Template || !reachable[a.ID] || !allowed.allowsAccount(a.ID) {
			continue
		}
		for _, name := range a.Configured {
			key := modelkey.Key(name)
			if cur, ok := hand[key]; !ok || a.ID < cur.owner {
				hand[key] = routableModel{key: key, spelling: name, owner: a.ID}
			}
		}
		for _, name := range a.Auto {
			key := modelkey.Key(name)
			if cur, ok := auto[key]; !ok || a.ID < cur.owner {
				auto[key] = routableModel{key: key, spelling: name, owner: a.ID}
			}
		}
	}
	union := make(map[string]struct{}, len(hand)+len(auto))
	for key := range hand {
		union[key] = struct{}{}
	}
	for key := range auto {
		union[key] = struct{}{}
	}
	for key := range union {
		spelling := pickSpelling(opts, key, hand, auto)
		if _, _, _, rejection := selectPolicy(opts, proj, spelling, ""); rejection != nil || !allowed.allowsModel(spelling) {
			continue
		}
		out = append(out, routableModel{key: key, spelling: spelling})
	}
	for name := range opts.Models {
		key := modelkey.Key(name)
		if _, in := union[key]; in || !allowed.allowsModel(name) {
			continue
		}
		if !defaultPolicyFallbacks(opts, proj, name) {
			continue
		}
		for _, fallback := range opts.fallbacks(allowed, name) {
			if _, in := union[modelkey.Key(fallback)]; in {
				out = append(out, routableModel{key: key, spelling: name})
				break
			}
		}
	}
	return sortModels(out)
}

func pickSpelling(opts Options, key string, hand, auto map[string]routableModel) string {
	if own, ok := opts.modelKeys[key]; ok {
		return own
	}
	if m, ok := hand[key]; ok {
		return m.spelling
	}
	return auto[key].spelling
}

func defaultPolicyFallbacks(opts Options, proj *projectRef, model string) bool {
	_, table, _, rejection := selectPolicy(opts, proj, model, "")
	if rejection != nil {
		return false
	}
	return mergePolicy(table, contract.GovernanceDefaults{}).Fallback
}

func sortModels(models []routableModel) []routableModel {
	slices.SortFunc(models, func(a, b routableModel) int { return strings.Compare(a.key, b.key) })
	return models
}

func chatReachable(set *pluginrt.Set, protos map[string]string, chatProto, adapter string) bool {
	proto, ok := protos[adapter]
	return ok && translates(set, chatProto, proto)
}

func translates(set *pluginrt.Set, from, to string) bool {
	if to == "" || to == from {
		return true
	}
	_, ok := set.Translator(from, to)
	return ok
}
