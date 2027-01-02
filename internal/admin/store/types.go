package store

import (
	"errors"
	"slices"
	"time"
)

type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

type UserStatus string

const (
	UserActive   UserStatus = "active"
	UserDisabled UserStatus = "disabled"
)

type TokenStatus string

const (
	TokenActive  TokenStatus = "active"
	TokenRevoked TokenStatus = "revoked"
	TokenExpired TokenStatus = "expired"
)

type AuthMethod string

const (
	AuthSession    AuthMethod = "session"
	AuthAdminToken AuthMethod = "admin_token"
	AuthBootstrap  AuthMethod = "bootstrap"
	AuthCLIOffline AuthMethod = "cli_offline"
)

const TokenPrefix = "gwa_"

const BootstrapTokenFile = "bootstrap-token"

const BootstrapTTL = 30 * time.Minute

var allPermissions = []string{
	"accounts.manage",
	"accounts.read_all",
	"auth.change_own_password",
	"auth.manage_own_tokens",
	"budgets.manage",
	"budgets.read_all",
	"budgets.read_own",
	"calls.read_all",
	"calls.read_own",
	"gateway.read",
	"gateway.reload",
	"keys.manage_all",
	"keys.manage_own",
	"pricing.manage",
	"projects.manage",
	"projects.read_all",
	"projects.read_own",
	"sources.read_scoped",
	"team.manage",
}

var memberPermissions = []string{
	"auth.change_own_password",
	"auth.manage_own_tokens",
	"budgets.read_own",
	"calls.read_own",
	"keys.manage_own",
	"projects.read_own",
	"sources.read_scoped",
}

var (
	ErrAlreadyInitialized     = errors.New("management store is already initialized")
	ErrNotInitialized         = errors.New("management store is not initialized")
	ErrInvalidBootstrapToken  = errors.New("bootstrap token is invalid")
	ErrBootstrapExpired       = errors.New("bootstrap token has expired")
	ErrInvalidUsername        = errors.New("username is invalid")
	ErrInvalidPassword        = errors.New("password must be 8 to 128 valid UTF-8 characters")
	ErrSamePassword           = errors.New("new password must differ from current password")
	ErrInvalidCurrentPassword = errors.New("current password is invalid")
	ErrLastAdminProtected     = errors.New("cannot disable or demote the last active administrator")
	ErrUserExists             = errors.New("username already exists")
	ErrUserNotFound           = errors.New("user not found")
	ErrInvalidRole            = errors.New("role must be admin or member")
	ErrInvalidTokenName       = errors.New("token name must be 1 to 128 characters")
	ErrInvalidPermissions     = errors.New("permissions must be a non-empty subset of the holder's current role permissions")
	ErrInvalidExpiry          = errors.New("expires_at must be in the future")
	ErrTokenNotFound          = errors.New("token not found")
	ErrStateLocked            = errors.New("management state directory is locked by another process")
	ErrSessionInvalidated     = errors.New("session or credential is no longer valid")
	ErrUserNotDisabled        = errors.New("user is not disabled")
	ErrAuditLogDegraded       = errors.New("management audit log rollback failed; restart required")
	ErrAuditEventTooLarge     = errors.New("management change is too large to record")
	ErrInvalidSourceAccess    = errors.New("source access is invalid")
	ErrInvalidModelAccess     = errors.New("model access is invalid")
	ErrExtraAccessForbidden   = errors.New("extra sources and extra models may only be set for members")
	ErrNameConflict           = errors.New("name or id is already in use")
	ErrInvalidGroup           = errors.New("group is invalid")
	ErrGroupNotFound          = errors.New("group not found")
	ErrInvalidProjectName     = errors.New("project name is invalid")
	ErrInvalidProject         = errors.New("project settings are invalid")
	ErrProjectNotFound        = errors.New("project not found")
	ErrMembershipNotFound     = errors.New("membership not found")
	ErrInvalidKeyName         = errors.New("key name must be 1 to 128 characters without surrounding white space")
	ErrInvalidKeyAccess       = errors.New("key access is invalid")
	ErrInvalidScope           = errors.New("key access names something that does not exist or is out of scope")
	ErrKeyWidened             = errors.New("key access may only be narrowed")
	ErrKeyNotFound            = errors.New("key not found")
	ErrKeyNotActive           = errors.New("key is disabled or expired")
	ErrKeyDepthExceeded       = errors.New("a derived key cannot derive further keys")
	ErrKeyLimitExceeded       = errors.New("active key limit reached")
	ErrKeyRateLimited         = errors.New("keys are being created too quickly")
)

type AuditActor struct {
	UserID     string     `json:"user_id"`
	AuthMethod AuthMethod `json:"auth_method"`
	TokenID    string     `json:"token_id,omitempty"`

	Recheck func(caller User, token *TokenMeta) error `json:"-"`
}

type Actor struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     Role   `json:"role"`
}

type User struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	Role               Role       `json:"role"`
	Status             UserStatus `json:"status"`
	PasswordHash       string     `json:"password_hash"`
	MustChangePassword bool       `json:"must_change_password"`
	AuthEpoch          uint64     `json:"auth_epoch"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`

	ExtraSources    *SourceAccess `json:"extra_sources,omitempty"`
	RestrictSources *SourceAccess `json:"restrict_sources,omitempty"`
	ExtraModels     *ModelAccess  `json:"extra_models,omitempty"`
	RestrictModels  *ModelAccess  `json:"restrict_models,omitempty"`
}

func (u User) clone() User {
	u.ExtraSources = u.ExtraSources.clone()
	u.RestrictSources = u.RestrictSources.clone()
	u.ExtraModels = u.ExtraModels.clone()
	u.RestrictModels = u.RestrictModels.clone()
	return u
}

func (u User) Actor() Actor {
	return Actor{ID: u.ID, Username: u.Username, Role: u.Role}
}

type TokenMeta struct {
	ID          string      `json:"id"`
	Prefix      string      `json:"prefix"`
	Name        string      `json:"name"`
	UserID      string      `json:"user_id,omitempty"`
	Permissions []string    `json:"permissions"`
	CreatedAt   time.Time   `json:"created_at"`
	ExpiresAt   *time.Time  `json:"expires_at"`
	Status      TokenStatus `json:"status"`
}

type TokenLookup struct {
	Known                bool
	Active               bool
	User                 User
	Token                TokenMeta
	EffectivePermissions []string
}

func AllPermissions() []string { return slices.Clone(allPermissions) }

func RolePermissions(role Role) []string {
	switch role {
	case RoleAdmin:
		return slices.Clone(allPermissions)
	case RoleMember:
		return slices.Clone(memberPermissions)
	default:
		return nil
	}
}

func EffectivePermissions(fixed []string, role Role) []string {
	allowed := RolePermissions(role)
	if len(allowed) == 0 || len(fixed) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(fixed))
	for _, perm := range fixed {
		if slices.Contains(allowed, perm) && !slices.Contains(out, perm) {
			out = append(out, perm)
		}
	}
	slices.Sort(out)
	return out
}

func ResolveIssuedPermissions(requested []string, role Role) ([]string, error) {
	allowed := RolePermissions(role)
	if len(allowed) == 0 {
		return nil, ErrInvalidRole
	}
	if requested == nil {
		return allowed, nil
	}
	if len(requested) == 0 {
		return nil, ErrInvalidPermissions
	}
	seen := make(map[string]struct{}, len(requested))
	out := make([]string, 0, len(requested))
	for _, p := range requested {
		if !slices.Contains(allowed, p) {
			return nil, ErrInvalidPermissions
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	slices.Sort(out)
	return out, nil
}
