package codexauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var ErrSeedInvalid = errors.New("codex login seed is invalid")

type Record struct {
	AccessToken  contract.Credential
	RefreshToken contract.Credential
	IDToken      contract.Credential
	AccountID    string
	LastRefresh  time.Time
}

type tokenJSON struct {
	IDToken      string  `json:"id_token"`
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	AccountID    *string `json:"account_id"`
}

type authJSON struct {
	AuthMode    string     `json:"auth_mode"`
	APIKey      *string    `json:"OPENAI_API_KEY"`
	Tokens      *tokenJSON `json:"tokens"`
	LastRefresh time.Time  `json:"last_refresh"`
}

func Fingerprint(seed []byte) string {
	sum := sha256.Sum256(seed)
	return hex.EncodeToString(sum[:])
}

func ParseSeed(seed []byte) (Record, error) {
	var a authJSON
	if json.Unmarshal(seed, &a) != nil || a.Tokens == nil || a.Tokens.RefreshToken == "" || (a.AuthMode != "" && a.AuthMode != "chatgpt") {
		return Record{}, ErrSeedInvalid
	}
	t := a.Tokens
	id, _ := identity(t.IDToken)
	if t.AccountID != nil && *t.AccountID != "" {
		id = *t.AccountID
	}
	return Record{AccessToken: secret(t.AccessToken), RefreshToken: secret(t.RefreshToken), IDToken: secret(t.IDToken), AccountID: id, LastRefresh: a.LastRefresh}, nil
}

func secret(s string) contract.Credential { return contract.NewCredential([]byte(s)) }

func claims(token string) map[string]json.RawMessage {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var c map[string]json.RawMessage
	if json.Unmarshal(b, &c) != nil {
		return nil
	}
	return c
}

func identity(token string) (accountID, plan string) {
	var c struct {
		AccountID string `json:"chatgpt_account_id"`
		Plan      string `json:"chatgpt_plan_type"`
	}
	_ = json.Unmarshal(claims(token)["https://api.openai.com/auth"], &c)
	return c.AccountID, c.Plan
}

type LoginIdentity struct {
	AccountID string
	Email     string
}

func (r Record) LoginIdentity() LoginIdentity {
	token := r.IDToken.Reveal()
	defer clear(token)
	var email string
	_ = json.Unmarshal(claims(string(token))["email"], &email)
	return LoginIdentity{AccountID: r.AccountID, Email: email}
}

func SeedLoginIdentity(seed []byte) LoginIdentity {
	record, err := ParseSeed(seed)
	if err != nil {
		return LoginIdentity{}
	}
	return record.LoginIdentity()
}

func (o LoginIdentity) Verifiable() bool { return o.AccountID != "" || o.Email != "" }

func (o LoginIdentity) Admits(fresh LoginIdentity) bool {
	sameEmail := strings.EqualFold(o.Email, fresh.Email)
	switch {
	case o.AccountID != "":
		return o.AccountID == fresh.AccountID && (o.Email == "" || fresh.Email == "" || sameEmail)
	case o.Email != "":
		return sameEmail
	}
	return true
}

func expiry(r Record) (time.Time, bool) {
	var n json.Number
	if json.Unmarshal(claims(string(r.AccessToken.Reveal()))["exp"], &n) != nil {
		return time.Time{}, false
	}
	v, err := n.Int64()
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(v, 0), true
}

func (r Record) AuthJSON() ([]byte, error) {
	var id *string
	if r.AccountID != "" {
		id = &r.AccountID
	}
	//nolint:gosec
	b, err := json.Marshal(authJSON{AuthMode: "chatgpt", Tokens: &tokenJSON{IDToken: string(r.IDToken.Reveal()), AccessToken: string(r.AccessToken.Reveal()), RefreshToken: string(r.RefreshToken.Reveal()), AccountID: id}, LastRefresh: r.LastRefresh.UTC()})
	if err != nil {
		return nil, errors.New("encode codex login seed failed")
	}
	return b, nil
}

func decodeRecord(b []byte) (Record, error) {
	r, err := ParseSeed(b)
	if err != nil || r.AccessToken.IsZero() {
		return Record{}, errors.New("invalid codex token record")
	}
	return r, nil
}
