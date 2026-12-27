package codexauth

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func identityToken(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func identitySeed(idToken string, extra map[string]any) []byte {
	tokens := map[string]any{"id_token": idToken, "access_token": "a", "refresh_token": "r"}
	for name, value := range extra {
		tokens[name] = value
	}
	raw, _ := json.Marshal(map[string]any{"tokens": tokens})
	return raw
}

func TestSeedLoginIdentityReadsAccountAndEmail(t *testing.T) {
	auth := map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "acct"}}
	for _, tt := range []struct {
		name string
		seed []byte
		want LoginIdentity
	}{
		{"both", identitySeed(identityToken(map[string]any{"https://api.openai.com/auth": auth["https://api.openai.com/auth"], "email": "U@Example.test"}), nil), LoginIdentity{"acct", "U@Example.test"}},
		{"no email", identitySeed(identityToken(auth), nil), LoginIdentity{AccountID: "acct"}},
		{"email only", identitySeed(identityToken(map[string]any{"email": "u@example.test"}), nil), LoginIdentity{Email: "u@example.test"}},
		{"account field wins", identitySeed(identityToken(auth), map[string]any{"account_id": "field"}), LoginIdentity{AccountID: "field"}},
		{"opaque id token", identitySeed("opaque", nil), LoginIdentity{}},
		{"email of wrong type", identitySeed(identityToken(map[string]any{"email": 5}), nil), LoginIdentity{}},
		{"not a seed", []byte("not json"), LoginIdentity{}},
		{"no refresh token", []byte(`{"tokens":{"id_token":"x"}}`), LoginIdentity{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := SeedLoginIdentity(tt.seed); got != tt.want {
				t.Fatalf("got %+v want %+v", got, tt.want)
			}
		})
	}
}

func TestLoginIdentityAdmitsFollowsTheDecisionTable(t *testing.T) {
	for _, tt := range []struct {
		name            string
		original, fresh LoginIdentity
		want, checkable bool
	}{
		{"same account and email", LoginIdentity{"a", "u@x"}, LoginIdentity{"a", "u@x"}, true, true},
		{"email case", LoginIdentity{"a", "u@x"}, LoginIdentity{"a", "U@X"}, true, true},
		{"other seat", LoginIdentity{"a", "u@x"}, LoginIdentity{"a", "v@x"}, false, true},
		{"original without email", LoginIdentity{AccountID: "a"}, LoginIdentity{"a", "v@x"}, true, true},
		{"fresh without email", LoginIdentity{"a", "u@x"}, LoginIdentity{AccountID: "a"}, true, true},
		{"other account", LoginIdentity{"a", "u@x"}, LoginIdentity{"b", "u@x"}, false, true},
		{"fresh without account", LoginIdentity{"a", "u@x"}, LoginIdentity{Email: "u@x"}, false, true},
		{"email only same", LoginIdentity{Email: "u@x"}, LoginIdentity{"b", "U@x"}, true, true},
		{"email only different", LoginIdentity{Email: "u@x"}, LoginIdentity{"b", "v@x"}, false, true},
		{"email only fresh without", LoginIdentity{Email: "u@x"}, LoginIdentity{AccountID: "b"}, false, true},
		{"nothing to compare", LoginIdentity{}, LoginIdentity{"b", "v@x"}, true, false},
		{"nothing on either side", LoginIdentity{}, LoginIdentity{}, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.original.Admits(tt.fresh); got != tt.want || tt.original.Verifiable() != tt.checkable {
				t.Fatalf("admits=%v verifiable=%v", got, tt.original.Verifiable())
			}
		})
	}
}
