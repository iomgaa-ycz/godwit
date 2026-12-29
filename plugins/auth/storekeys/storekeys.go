package storekeys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const ID = "store-keys"

func init() {
	contract.Register(contract.Manifest{
		ID:       ID,
		Slots:    []string{"auth"},
		Builtin:  true,
		Requires: []string{authapi.AccountSourceTagsService, authapi.AdminAuthSnapshotService},
		Provides: []string{authapi.StoredKeysService},
		Apply:    apply,
	})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}
	tags, err := service[authapi.AccountSourceTags](ctx, authapi.AccountSourceTagsService)
	if err != nil {
		return err
	}
	keys, err := service[authapi.AdminAuthSnapshot](ctx, authapi.AdminAuthSnapshotService)
	if err != nil {
		return err
	}
	a := &auth{tags: tags, keys: keys}
	undo, err := ctx.Registry().Auth(ctx.ID(), a)
	if err != nil {
		return fmt.Errorf("%s: register auth: %w", ID, err)
	}
	ctx.OnDispose(undo)
	if err := ctx.Provide(authapi.StoredKeysService, a); err != nil {
		return fmt.Errorf("%s: provide %s: %w", ID, authapi.StoredKeysService, err)
	}
	return nil
}

func service[T any](ctx contract.Ctx, name string) (T, error) {
	v, _ := ctx.Service(name)
	s, ok := v.(T)
	if !ok {
		return s, fmt.Errorf("%s: the service %s is a %T", ID, name, v)
	}
	return s, nil
}

func checkConfig(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return fmt.Errorf("%s: takes no configuration (only null or {}): %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: configuration has data after its JSON value", ID)
	}
	return nil
}

type auth struct {
	tags authapi.AccountSourceTags
	keys authapi.AdminAuthSnapshot
}

var (
	_ contract.Auth     = (*auth)(nil)
	_ authapi.KeyLister = (*auth)(nil)
)

func (a *auth) ListKeys(context.Context) ([]authapi.KeyInfo, error) {
	keys := a.keys.AuthSnapshot().UsableKeys(time.Now())
	out := make([]authapi.KeyInfo, len(keys))
	for i, k := range keys {
		out[i] = authapi.KeyInfo{ID: k.ID, Projects: k.Projects, NoProject: string(k.NoProject)}
	}
	return out, nil
}

func (a *auth) Authenticate(_ context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	if env == nil {
		return contract.AuthVerdict{}, nil
	}
	project, malformed := authapi.DeclaredProject(env.Header)
	snapshot, tags, now := a.keys.AuthSnapshot(), a.tags.AccountSourceTags().ByAccount, time.Now()
	var accepted contract.AuthVerdict
	for _, k := range env.Keys {
		v := authenticate(snapshot, k, env.PeerIP, project, tags, now)
		if !v.Known {
			continue
		}
		if reject := refusal(v.Reject, malformed); reject != nil {
			return contract.AuthVerdict{KeyID: v.KeyID, DeclaredProject: v.DeclaredProject, Reject: reject}, nil //nolint:nilerr
		}
		if accepted.Caller == nil {
			accepted = contract.AuthVerdict{Caller: callerOf(v), AllowedAccounts: v.AllowedAccounts, AllowedModels: v.AllowedModels}
		}
	}
	return accepted, nil
}

func authenticate(snapshot *store.AuthSnapshot, k contract.Credential, peer netip.Addr, project string, tags map[string][]string, now time.Time) store.KeyVerdict {
	presented := k.Reveal()
	defer clear(presented)
	if !bytes.HasPrefix(presented, []byte(store.KeyPrefix)) {
		return store.KeyVerdict{}
	}
	return snapshot.AuthenticateKey(string(presented), peer, project, tags, now)
}

func callerOf(v store.KeyVerdict) *contract.Caller {
	c := &contract.Caller{KeyID: v.KeyID}
	if v.Project != "" {
		c.Tags = map[string]string{contract.TagProject: v.Project}
	}
	return c
}

func refusal(reason store.KeyReject, malformed *contract.Reject) *contract.Reject {
	switch reason {
	case store.KeyRejectDisabled:
		return &contract.Reject{Status: http.StatusUnauthorized, Code: string(reason), Message: "this key is disabled"}
	case store.KeyRejectExpired:
		return &contract.Reject{Status: http.StatusUnauthorized, Code: string(reason), Message: "this key has expired"}
	case store.KeyRejectAddress:
		return &contract.Reject{Status: http.StatusForbidden, Code: string(reason), Message: "this key may not be used from this address"}
	}
	if malformed != nil {
		return malformed
	}
	switch reason {
	case "":
		return nil
	case store.KeyRejectProjectRequired:
		return authapi.ProjectRequired()
	case store.KeyRejectProjectNotAllowed:
		return authapi.ProjectNotAllowed()
	default:
		return &contract.Reject{Status: http.StatusUnauthorized, Message: "this key is refused"}
	}
}
