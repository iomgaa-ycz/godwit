package godwit

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

// CallPathItem is one step on the way of a call: an attempt, a wait or a skip.
//
// Kind is attempt, wait or skip, and the field of that name is set. For a kind this
// version does not know, only Kind and Raw are set.
type CallPathItem struct {
	Kind    string
	Attempt *CallPathAttempt
	Wait    *CallPathWait
	Skip    *CallPathSkip
	Raw     json.RawMessage
}

// Capabilities tells what the current credential may use.
//
// Initialized is false until the gateway has its first administrator; the other
// fields are then empty. Features is all false when the gateway reports none.
type Capabilities struct {
	Initialized        bool
	Authenticated      bool
	MustChangePassword bool
	Actor              *CapabilitiesActor
	Features           CapabilitiesFeatures
	Permissions        []string
	Raw                json.RawMessage
}

// CodexLoginModel is one model of a new Codex account. Alias is the name callers
// use, empty for the same name.
type CodexLoginModel struct {
	Name  string
	Alias string
}

// MarshalJSON writes the model as a string, or as an object when it has an alias.
func (m CodexLoginModel) MarshalJSON() ([]byte, error) {
	if m.Alias == "" {
		return encodeJSON(m.Name)
	}
	return encodeJSON(map[string]string{"name": m.Name, "alias": m.Alias})
}

// Restored reports whether the quota was restored.
func (r *Restore) Restored() bool {
	return r.Result == "restored"
}

// Revoked reports whether the token was revoked.
func (r *RevokeMyTokenResult) Revoked() bool {
	return r.Result == "revoked"
}

// OK reports whether every source was applied and every file is being watched.
func (r *Reload) OK() bool {
	return len(r.WatchErrors) == 0 &&
		!slices.ContainsFunc(r.Results, func(source ReloadSource) bool { return source.Result != "applied" })
}

// Skipped returns the sources that were left out of the reload.
func (r *Reload) Skipped() []ReloadSource {
	var skipped []ReloadSource
	for _, source := range r.Results {
		if source.Result == "skipped" {
			skipped = append(skipped, source)
		}
	}
	return skipped
}

// Terminal reports whether the login has ended. A status this version does not know
// counts as ended.
func (s *CodexLoginStatus) Terminal() bool {
	return s.Status != "pending" && s.Status != "writing"
}

func (s *CodexLoginStatus) check() error {
	switch {
	case s.Session == "":
		return errors.New(".session: empty")
	case s.Status == "done" && s.PlanType == nil:
		return errors.New(".plan_type: missing")
	case s.Status == "failed" && s.Error == nil:
		return errors.New(".error: missing")
	}
	return nil
}

func (s *CodexLoginStarted) check() error {
	if s.Session == "" || s.VerificationURL == "" || s.UserCode == "" || s.ExpiresAt == "" {
		return errors.New("empty login field")
	}
	return nil
}

func (i *CallPathItem) parse(raw json.RawMessage) error {
	var tag struct {
		Kind string `json:"kind"`
	}
	if err := decode(raw, reflect.ValueOf(&tag).Elem()); err != nil {
		return err
	}
	*i = CallPathItem{Kind: tag.Kind, Raw: bytes.Clone(raw)}
	switch tag.Kind {
	case "attempt":
		return decode(raw, reflect.ValueOf(&i.Attempt).Elem())
	case "wait":
		return decode(raw, reflect.ValueOf(&i.Wait).Elem())
	case "skip":
		return decode(raw, reflect.ValueOf(&i.Skip).Elem())
	}
	return nil
}

func (c *Capabilities) parse(raw json.RawMessage) error {
	var tag struct {
		Initialized bool `json:"initialized"`
	}
	if err := decode(raw, reflect.ValueOf(&tag).Elem()); err != nil {
		return err
	}
	*c = Capabilities{Initialized: tag.Initialized, Raw: bytes.Clone(raw)}
	if !tag.Initialized {
		return nil
	}
	var body struct {
		Authenticated      bool                       `json:"authenticated"`
		MustChangePassword bool                       `json:"must_change_password"`
		Actor              *CapabilitiesActor         `json:"actor"`
		Features           map[string]json.RawMessage `json:"features"`
		Permissions        []string                   `json:"permissions"`
	}
	if err := decode(raw, reflect.ValueOf(&body).Elem()); err != nil {
		return err
	}
	if len(body.Features) > 0 {
		var whole struct {
			Features CapabilitiesFeatures `json:"features"`
		}
		if err := decode(raw, reflect.ValueOf(&whole).Elem()); err != nil {
			return err
		}
		c.Features = whole.Features
	}
	c.Authenticated = body.Authenticated
	c.MustChangePassword = body.MustChangePassword
	c.Actor = body.Actor
	c.Permissions = body.Permissions
	return nil
}
