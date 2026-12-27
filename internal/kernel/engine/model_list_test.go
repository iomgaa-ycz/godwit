package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func newModelListFx(t *testing.T, mods ...func(*fx)) *fx {
	t.Helper()
	mods = append(mods, func(f *fx) { f.inPath = chatCompletionsPath })
	return newFx(t, mods...)
}

func newListingModelListFx(t *testing.T, mods ...func(*fx)) *fx {
	t.Helper()
	return newListFx(t, &listProbe{}, append(mods, func(f *fx) { f.inPath = chatCompletionsPath })...)
}

func modelListHeader(extra ...func(http.Header)) http.Header {
	h := http.Header{"X-Key": {goodKey}}
	for _, set := range extra {
		set(h)
	}
	return h
}

func (f *fx) modelList(method, path string, header http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	for k, vs := range header {
		r.Header[k] = slices.Clone(vs)
	}
	rec := httptest.NewRecorder()
	f.eng.ServeModelList(rec, r)
	return rec
}

func (f *fx) callWith(header http.Header) *httptest.ResponseRecorder {
	r := f.req(body("m", false))
	for k, vs := range header {
		r.Header[k] = slices.Clone(vs)
	}
	return f.serveReq(r)
}

func listedIDs(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var answer struct {
		Object string `json:"object"`
		Data   []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Created int64  `json:"created"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
		HasMore bool   `json:"has_more"`
		FirstID string `json:"first_id"`
		LastID  string `json:"last_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("answer %q is not JSON: %v", rec.Body, err)
	}
	if answer.Object != "list" || answer.HasMore {
		t.Fatalf("answer %+v, want a list that has no more pages", answer)
	}
	var ids []string
	for _, m := range answer.Data {
		if m.Object != "model" || m.Created != 0 || m.OwnedBy != "godwit" {
			t.Fatalf("model %+v, want object model, created 0 and owner godwit", m)
		}
		ids = append(ids, m.ID)
	}
	if len(answer.Data) > 0 && (answer.FirstID != ids[0] || answer.LastID != ids[len(ids)-1]) {
		t.Fatalf("first_id %q last_id %q, want %q and %q", answer.FirstID, answer.LastID, ids[0], ids[len(ids)-1])
	}
	if len(answer.Data) == 0 && (answer.FirstID != "" || answer.LastID != "") {
		t.Fatalf("first_id %q last_id %q, want both absent for an empty list", answer.FirstID, answer.LastID)
	}
	return ids
}

func TestModelListNeedsAChatIngress(t *testing.T) {
	f := newFx(t)
	defer f.stop()
	for _, path := range []string{"/v1/models", "/v1/models/x"} {
		rec := f.modelList(http.MethodGet, path, modelListHeader())
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "404 page not found") {
			t.Fatalf("%s got %d %q, want a plain-text 404", path, rec.Code, rec.Body)
		}
	}
	if f.count(SlotEngine, "", EventModelListServed) != 0 || f.count(SlotEngine, "", EventModelListRefused) != 0 {
		t.Fatal("a deployment without a Chat ingress must not count list answers")
	}
}

func TestModelListAuthStepsAreTheSameAsTheCall(t *testing.T) {
	for _, c := range []struct {
		name   string
		mods   []func(*fx)
		header []func(http.Header)
		status int
	}{
		{
			"receive refuses a bad control header", nil,
			[]func(http.Header){func(h http.Header) { h.Set(contract.HeaderPolicy, "") }},
			http.StatusBadRequest,
		},
		{
			"direct key flag without a key", nil,
			[]func(http.Header){func(h http.Header) { h.Set(contract.HeaderDirectKey, "1") }},
			http.StatusBadRequest,
		},
		{
			"unknown key", nil,
			[]func(http.Header){func(h http.Header) { h.Set("X-Key", "not-a-key") }},
			http.StatusUnauthorized,
		},
		{"project not allowed", []func(*fx){func(f *fx) {
			f.authResult = &contract.AuthVerdict{Reject: &contract.Reject{Status: http.StatusForbidden, Code: "project_not_allowed", Message: "no"}}
		}}, nil, http.StatusForbidden},
		{"receive body too large", []func(*fx){func(f *fx) {
			f.in.receiveErr = &contract.Reject{Status: http.StatusRequestEntityTooLarge, Message: "too big"}
		}}, nil, http.StatusRequestEntityTooLarge},
		{"auth errors", []func(*fx){func(f *fx) { f.auth.err = errors.New("auth failed") }}, nil, http.StatusInternalServerError},
		{"auth panics", []func(*fx){func(f *fx) { f.panicAt("auth.Authenticate") }}, nil, http.StatusInternalServerError},
		{"identity and refusal together", []func(*fx){func(f *fx) {
			f.authResult = &contract.AuthVerdict{Caller: &contract.Caller{KeyID: "k"}, Reject: &contract.Reject{Status: http.StatusForbidden, Message: "no"}}
		}}, nil, http.StatusInternalServerError},
		{
			"direct keys are off", nil,
			[]func(http.Header){func(h http.Header) { h.Set(headerUpstreamKey, "sk-upstream-test") }},
			http.StatusForbidden,
		},
		{"the key may not bring its own", []func(*fx){func(f *fx) {
			f.opts.AllowDirectKeys = true
			f.auth.caller = &contract.Caller{KeyID: "k"}
		}}, []func(http.Header){func(h http.Header) { h.Set(headerUpstreamKey, "sk-upstream-test") }}, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := newFx(t, c.mods...)
			defer calls.stop()
			lists := newModelListFx(t, c.mods...)
			defer lists.stop()

			callRec := calls.callWith(modelListHeader(c.header...))
			listRec := lists.modelList(http.MethodGet, "/v1/models", modelListHeader(c.header...))
			if listRec.Code != c.status || callRec.Code != c.status {
				t.Fatalf("list %d call %d, want %d for both", listRec.Code, callRec.Code, c.status)
			}
			if listRec.Body.String() != callRec.Body.String() {
				t.Fatalf("list body %q, call body %q: they must be written by the same ingress", listRec.Body, callRec.Body)
			}
			if lists.count(SlotEngine, "", EventModelListRefused) != 1 {
				t.Fatal("a refused model list request must be counted once")
			}
			if lists.count(SlotEngine, "", EventModelListServed) != 0 {
				t.Fatal("a refused model list request must not be counted as served")
			}
			if recs := lists.obs.records(); len(recs) != 0 {
				t.Fatalf("a model list request sent %d observer records, want none", len(recs))
			}
			for name := range listRec.Header() {
				if strings.HasPrefix(strings.ToLower(name), "x-godwit-") {
					t.Fatalf("the answer carries the header %s", name)
				}
			}
		})
	}
}

func TestModelListRefusesEveryMethodButGet(t *testing.T) {
	f := newModelListFx(t)
	defer f.stop()
	for _, method := range []string{http.MethodPost, http.MethodHead, http.MethodPut, http.MethodDelete} {
		rec := f.modelList(method, "/v1/models", modelListHeader())
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("%s got %d with Allow %q, want 405 with Allow: GET", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	if f.count(SlotEngine, "", EventModelListRefused) != 4 {
		t.Fatal("every refused method must be counted")
	}
}

func TestModelListDeduplicatesSortsAndPicksTheSpelling(t *testing.T) {
	f := newListingModelListFx(t, func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{"ALPHA": {}}
		f.accounts = []account.Account{
			{ID: "b", Adapter: "up", Models: []string{"Beta"}},
			{ID: "c", Adapter: "up", Models: []string{"BETA"}},
			{ID: "a", Adapter: "up", Models: []string{"alpha"}, AutoModels: true, AutoModelsSet: true},
		}
	})
	defer f.stop()
	id := identityOf(t, f, "a")
	if _, err := f.acct.SetGoodList("a", id, []string{"Gamma"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}

	rec := f.modelList(http.MethodGet, "/v1/models", modelListHeader())
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d with %q, want 200 and application/json", rec.Code, rec.Header().Get("Content-Type"))
	}
	if got := listedIDs(t, rec); !slices.Equal(got, []string{"ALPHA", "Beta", "Gamma"}) {
		t.Fatalf("ids %v, want ALPHA (the models configuration), Beta (the smallest account) and Gamma (the listed name)", got)
	}
	if f.count(SlotEngine, "", EventModelListServed) != 1 {
		t.Fatal("a served list must be counted once")
	}
	if recs := f.obs.records(); len(recs) != 0 {
		t.Fatalf("a model list request sent %d observer records, want none", len(recs))
	}
	for name := range rec.Header() {
		if strings.HasPrefix(strings.ToLower(name), "x-godwit-") {
			t.Fatalf("the answer carries the header %s", name)
		}
	}
}

func TestModelListRetrievesOneModel(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{"Alpha"}}}
	})
	defer f.stop()

	rec := f.modelList(http.MethodGet, "/v1/models/alpha", modelListHeader())
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %q, want 200", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"id":"Alpha"`) || !strings.Contains(rec.Body.String(), `"owned_by":"godwit"`) {
		t.Fatalf("answer %q, want the object of the listed model", rec.Body)
	}

	for _, c := range []struct{ name, path, want string }{
		{"unknown", "/v1/models/nope", "nope"},
		{"with a slash", "/v1/models/a/b", "a/b"},
		{"percent encoded", "/v1/models/%2F", "/"},
		{"too long", "/v1/models/" + strings.Repeat("x", 300), strings.Repeat("x", 256) + "…"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := f.modelList(http.MethodGet, c.path, modelListHeader())
			if rec.Code != http.StatusNotFound {
				t.Fatalf("got %d %q, want 404", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), "model_not_found") ||
				!strings.Contains(rec.Body.String(), `model "`+c.want+`" is not served by this gateway`) {
				t.Fatalf("answer %q, want the model_not_found rejection with %q", rec.Body, c.want)
			}
		})
	}
	if f.count(SlotEngine, "", EventModelListRefused) != 4 {
		t.Fatal("every failed retrieval must be counted as refused")
	}
}

func TestModelListIgnoresRuntimeState(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.accounts = []account.Account{
			{ID: "cooling", Adapter: "up", Models: []string{"m1"}},
			{ID: "locked", Adapter: "up", Models: []string{"m2"}},
		}
	})
	defer f.stop()
	now := time.Now()
	if err := f.acct.Fail("cooling", 1, "m1", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(time.Hour)},
	}, false, now); err != nil {
		t.Fatal(err)
	}
	if err := f.acct.Fail("locked", 1, "m2", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
	}, false, now); err != nil {
		t.Fatal(err)
	}
	rec := f.modelList(http.MethodGet, "/v1/models", modelListHeader())
	if got := listedIDs(t, rec); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("ids %v, want both models although their accounts cool or are locked", got)
	}
}

func TestModelListCountsOnlyChatReachableAccounts(t *testing.T) {
	accounts := []account.Account{
		{ID: "same", Adapter: "up", Models: []string{"m1"}},
		{ID: "other", Adapter: "far", Models: []string{"m2"}},
	}
	ups := func(f *fx) {
		f.ups = append(f.ups, &fakeUpstream{f: f, name: "far", proto: protoUp})
		f.accounts = accounts
	}
	f := newModelListFx(t, ups)
	defer f.stop()
	if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("ids %v, want only the model of the account the Chat ingress can reach", got)
	}

	g := newModelListFx(t, ups, func(f *fx) { f.translator = &fakeTranslator{f: f} })
	defer g.stop()
	if got := listedIDs(t, g.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("ids %v, want both models once a translator is registered", got)
	}
}

func TestModelListWithAnUpstreamKeyLooksAtTheFirstTemplateOnly(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.opts.AllowDirectKeys = true
		f.auth.caller = &contract.Caller{KeyID: "k", DirectKey: true}
		f.accounts = []account.Account{
			{ID: "plain", Adapter: "up", Models: []string{"m1"}},
			{ID: "t1", Adapter: "up", Models: []string{"TM"}, Template: true},
			{ID: "t2", Adapter: "up", Models: []string{"tm", "only-second"}, Template: true},
		}
	})
	defer f.stop()
	header := modelListHeader(func(h http.Header) { h.Set(headerUpstreamKey, "sk-upstream-test") })
	if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", header)); !slices.Equal(got, []string{"only-second", "TM"}) {
		t.Fatalf("ids %v, want the first template's spelling and no model of an ordinary account", got)
	}
}

func TestModelListExpandsOnlyTheDefaultPolicyFallbacks(t *testing.T) {
	f := newModelListFx(t, withPolicy("online", fallbackOnline()), func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{
			"alias":    {Policy: "online", Fallback: []string{"served"}},
			"dangling": {Policy: "online", Fallback: []string{"nowhere"}},
			"off":      {Fallback: []string{"served"}},
		}
		f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{"served"}}}
	})
	defer f.stop()
	got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader()))
	if !slices.Equal(got, []string{"alias", "served"}) {
		t.Fatalf("ids %v, want the served model and the key whose default policy falls back to it", got)
	}
}

func TestModelListCountsUndeterminedAccountsByTheirCurrentSet(t *testing.T) {
	f := newListingModelListFx(t, func(f *fx) {
		f.accounts = []account.Account{
			{ID: "known", Adapter: "up", Models: []string{"m1"}},
			{ID: "unset", Adapter: "up", AutoModels: true, AutoModelsSet: true},
		}
	})
	defer f.stop()
	if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("ids %v, want the undetermined account to contribute nothing yet", got)
	}
	id := identityOf(t, f, "unset")
	if _, err := f.acct.SetGoodList("unset", id, []string{"m2"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("ids %v, want the listed name once the account has a list", got)
	}
}

func TestModelListIgnoresQueryParameters(t *testing.T) {
	f := newModelListFx(t, func(f *fx) {
		f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{"m1", "m2"}}}
	})
	defer f.stop()
	rec := f.modelList(http.MethodGet, "/v1/models?limit=1&after_id=m1", modelListHeader())
	if got := listedIDs(t, rec); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("ids %v, want the complete list whatever the query", got)
	}
}
