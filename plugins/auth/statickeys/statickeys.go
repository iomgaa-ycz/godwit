package statickeys

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "static-keys"

const (
	reservedProject       = "none"
	personalProjectPrefix = "~"
)

const adminTokenPrefix = "gwa_"

const (
	refusalType = "permission_error"
	refusalCode = "project_not_allowed"
)

func init() {
	contract.Register(contract.Manifest{
		ID:       ID,
		Slots:    []string{"auth"},
		Builtin:  true,
		Provides: []string{authapi.ServiceName},
		Apply:    apply,
	})
}

type config struct {
	Keys      []entry         `json:"keys"`
	NoProject json.RawMessage `json:"no_project"`
}

type entry struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Tenant string `json:"tenant"`
	Group  string `json:"group"`

	Tags map[string]string `json:"tags"`

	Projects []string `json:"projects"`

	DirectKey bool `json:"direct_key"`

	NoProject json.RawMessage `json:"no_project"`
}

type known struct {
	key []byte

	caller    contract.Caller
	projects  map[string]struct{}
	noProject string
}

type auth struct {
	keys []known
}

type keyLister struct {
	infos []authapi.KeyInfo
}

var _ authapi.KeyLister = (*keyLister)(nil)

func (l *keyLister) ListKeys(context.Context) ([]authapi.KeyInfo, error) {
	out := make([]authapi.KeyInfo, len(l.infos))
	for i, k := range l.infos {
		k.Projects = slices.Clone(k.Projects)
		out[i] = k
	}
	return out, nil
}

func (a *auth) lister() *keyLister {
	infos := make([]authapi.KeyInfo, len(a.keys))
	for i, k := range a.keys {
		projects := make([]string, 0, len(k.projects))
		for p := range k.projects {
			projects = append(projects, p)
		}
		slices.Sort(projects)
		infos[i] = authapi.KeyInfo{ID: k.caller.KeyID, Projects: projects, DirectKey: k.caller.DirectKey, NoProject: k.noProject}
	}
	return &keyLister{infos: infos}
}

func apply(ctx contract.Ctx) error {
	a, err := parse(ctx.Config())
	if err != nil {
		return err
	}
	for _, k := range a.keys {
		if len(k.projects) == 0 && k.noProject == noProjectReject {
			slog.Warn("key must name a project but lists none; every call with it is refused", "plugin", ID, "key", k.caller.KeyID)
		}
	}
	undo, err := ctx.Registry().Auth(ctx.ID(), a)
	if err != nil {
		return fmt.Errorf("%s: register auth: %w", ID, err)
	}
	ctx.OnDispose(undo)
	if err := ctx.Provide(authapi.ServiceName, a.lister()); err != nil {
		return fmt.Errorf("%s: provide %s: %w", ID, authapi.ServiceName, err)
	}
	return nil
}

const knownFields = "keys, no_project at the top level; id, key, tenant, group, tags, projects, direct_key, no_project in each entry of keys"

const (
	noProjectAllow  = "allow"
	noProjectReject = "reject"
)

func noProjectOf(raw json.RawMessage, inherited string) (string, error) {
	if raw == nil {
		return inherited, nil
	}
	var value any
	if json.Unmarshal(raw, &value) == nil {
		switch value {
		case noProjectAllow, noProjectReject:
			return value.(string), nil
		case "personal":
			return "", errors.New("no_project: personal is not supported in this version; use allow or reject")
		}
	}
	return "", errors.New("no_project must be allow or reject")
}

func decodeError(raw json.RawMessage) error {
	var c config
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&c); err != nil {
		return fmt.Errorf("%s: decode configuration: %w", ID, err)
	}
	return fmt.Errorf("%s: decode configuration: the configuration has an unknown field (its name is not shown, since a caller key written in the wrong place would reach the log); the known fields are: %s", ID, knownFields)
}

func parse(raw json.RawMessage) (*auth, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("%s: no configuration; it must list the caller keys", ID)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c config
	if dec.Decode(&c) != nil {
		return nil, decodeError(raw)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: configuration has data after its JSON object", ID)
	}

	if len(c.Keys) == 0 {
		return nil, fmt.Errorf("%s: keys is empty; list at least one caller key", ID)
	}
	pluginNoProject, err := noProjectOf(c.NoProject, noProjectAllow)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ID, err)
	}
	ids := make(map[string]int, len(c.Keys))
	secrets := make(map[string]int, len(c.Keys))
	a := &auth{keys: make([]known, 0, len(c.Keys))}
	for i, e := range c.Keys {
		if e.ID == "" {
			return nil, fmt.Errorf("%s: keys[%d] has no id", ID, i)
		}
		if e.Key == "" {
			return nil, fmt.Errorf("%s: keys[%d] (id %q) has no key", ID, i, e.ID)
		}

		if strings.TrimSpace(e.Key) != e.Key {
			return nil, fmt.Errorf("%s: keys[%d] (id %q) has white space around its key; remove it, since a request's key is trimmed and would never match", ID, i, e.ID)
		}
		if strings.HasPrefix(e.Key, adminTokenPrefix) {
			return nil, fmt.Errorf("%s: keys[%d] (id %q) has a key starting with %q, which is reserved for management API tokens", ID, i, e.ID, adminTokenPrefix)
		}
		if j, dup := ids[e.ID]; dup {
			return nil, fmt.Errorf("%s: keys[%d] and keys[%d] have the same id %q", ID, j, i, e.ID)
		}
		ids[e.ID] = i

		if j, dup := secrets[e.Key]; dup {
			return nil, fmt.Errorf("%s: keys[%d] (id %q) and keys[%d] (id %q) have the same key",
				ID, j, c.Keys[j].ID, i, e.ID)
		}
		secrets[e.Key] = i
		projects, err := checkTagsAndProjects(e)
		if err != nil {
			return nil, fmt.Errorf("%s: keys[%d] (id %q): %w", ID, i, e.ID, err)
		}
		noProject, err := noProjectOf(e.NoProject, pluginNoProject)
		if err != nil {
			return nil, fmt.Errorf("%s: keys[%d] (id %q): %w", ID, i, e.ID, err)
		}
		a.keys = append(a.keys, known{
			key: []byte(e.Key),
			caller: contract.Caller{
				Tenant:    e.Tenant,
				KeyID:     e.ID,
				Group:     e.Group,
				Tags:      maps.Clone(e.Tags),
				DirectKey: e.DirectKey,
			},
			projects:  projects,
			noProject: noProject,
		})
	}
	return a, nil
}

func checkTagsAndProjects(e entry) (map[string]struct{}, error) {
	if err := contract.ValidateTags(e.Tags); err != nil {
		return nil, fmt.Errorf("tags: %w", err)
	}
	if _, ok := e.Tags[contract.TagProject]; ok {
		return nil, fmt.Errorf("tags has the key %q, which is written only from the request header %s; list the project in projects", contract.TagProject, contract.HeaderProject)
	}
	set := make(map[string]struct{}, len(e.Projects))
	for j, p := range e.Projects {
		if p == "" || strings.TrimSpace(p) != p {
			return nil, fmt.Errorf("projects[%d] is empty or has white space around it", j)
		}
		if _, dup := set[p]; dup {
			return nil, fmt.Errorf("projects[%d] is a project listed before", j)
		}
		if strings.HasPrefix(p, personalProjectPrefix) {
			return nil, fmt.Errorf("projects[%d]: project names starting with %q are reserved", j, personalProjectPrefix)
		}
		set[p] = struct{}{}
		if err := contract.ValidateTags(withProject(e.Tags, p)); err != nil {
			return nil, fmt.Errorf("projects[%d]: the tags with the project: %w", j, err)
		}
	}
	return set, nil
}

func withProject(tags map[string]string, project string) map[string]string {
	out := make(map[string]string, len(tags)+1)
	maps.Copy(out, tags)
	out[contract.TagProject] = project
	return out
}

func (a *auth) find(k contract.Credential) int {
	presented := k.Reveal()
	defer clear(presented)
	match := -1
	for i := range a.keys {
		eq := subtle.ConstantTimeCompare(presented, a.keys[i].key)
		match = subtle.ConstantTimeSelect(eq, i, match)
	}
	if bytes.HasPrefix(presented, []byte(adminTokenPrefix)) {
		return -1
	}
	return match
}

func (a *auth) Authenticate(_ context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	if env == nil {
		return contract.AuthVerdict{}, nil
	}
	matched := make([]int, len(env.Keys))
	for i, k := range env.Keys {
		matched[i] = a.find(k)
	}
	project, malformed := projectOf(env.Header)
	var verdict contract.AuthVerdict
	for _, m := range matched {
		if m < 0 {
			continue
		}
		c, refusal := a.keys[m].identity(project, malformed)
		if verdict.Reject == nil && refusal != nil {
			verdict.Reject = refusal
			verdict.KeyID = a.keys[m].caller.KeyID
			if malformed == nil && project != reservedProject {
				verdict.DeclaredProject = project
			}
		}
		if verdict.Caller == nil {
			verdict.Caller = c
		}
	}

	if verdict.Reject != nil {
		verdict.Caller = nil
	}
	return verdict, nil
}

func projectOf(h http.Header) (string, *contract.Reject) {
	vs := h.Values(contract.HeaderProject)
	switch len(vs) {
	case 0:
		return "", nil
	case 1:
		if p := strings.TrimSpace(vs[0]); p != "" {
			return p, nil
		}
		return "", &contract.Reject{Status: http.StatusBadRequest, Message: contract.HeaderProject + " is empty"}
	}
	return "", &contract.Reject{Status: http.StatusBadRequest, Message: contract.HeaderProject + " is given more than once"}
}

func (k *known) identity(project string, malformed *contract.Reject) (*contract.Caller, *contract.Reject) {
	if malformed != nil {
		return nil, malformed
	}
	c := k.caller
	if project == "" && k.noProject == noProjectReject {
		return nil, &contract.Reject{Status: http.StatusBadRequest, Code: "project_required", Message: "this key must name a project in " + contract.HeaderProject}
	}
	if project == "" {
		c.Tags = maps.Clone(c.Tags)
		return &c, nil
	}
	if _, ok := k.projects[project]; !ok {
		return nil, &contract.Reject{
			Status:  http.StatusForbidden,
			Message: "this key may not be used for the project named in " + contract.HeaderProject,
			Type:    refusalType,
			Code:    refusalCode,
		}
	}
	c.Tags = withProject(c.Tags, project)
	return &c, nil
}
