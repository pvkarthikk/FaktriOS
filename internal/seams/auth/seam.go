// Package auth defines the auth.rbac capability seam (S1, R1, N6, N7, R13, R14).
package auth

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the authentication and RBAC service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "auth.rbac"

// Role represents a FaktriOS RBAC privilege level.
type Role string

const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleApprover Role = "approver"
	RoleAdmin    Role = "admin"
)

// RoleRank orders roles from lowest to highest privilege.
func RoleRank(r Role) int {
	switch r {
	case RoleViewer:
		return 1
	case RoleOperator:
		return 2
	case RoleApprover:
		return 3
	case RoleAdmin:
		return 4
	default:
		return 0
	}
}

// ValidRole reports whether r is a valid RBAC role.
func ValidRole(r Role) bool {
	return RoleRank(r) > 0
}

// RoleBinding scopes a principal's role to factory, bay, or bay/environment (N7).
type RoleBinding struct {
	PrincipalID string `json:"principal_id"`
	Role        Role   `json:"role"`
	ScopeType   string `json:"scope_type"` // "factory", "bay", "environment"
	ScopeID     string `json:"scope_id"`   // "*", "<bay-id>", "<bay-id>/<env>"
}

// Principal represents a human or service actor in SQLite.
type Principal struct {
	ID          string        `json:"id"`
	DisplayName string        `json:"display_name"`
	Kind        string        `json:"kind"` // "human" or "service"
	Enabled     bool          `json:"enabled"`
	CreatedAt   string        `json:"created_at"`
	Bindings    []RoleBinding `json:"bindings,omitempty"`
}

// Session represents a verified bearer session.
type Session struct {
	TokenID     string        `json:"token_id"`
	PrincipalID string        `json:"principal_id"`
	Profile     string        `json:"profile"`
	Role        Role          `json:"role"` // highest factory role or effective role
	Bindings    []RoleBinding `json:"bindings"`
	ExpiresAt   string        `json:"expires_at"`
}

// InitResult is returned by InitAdmin with the one-time offline recovery key (R14).
type InitResult struct {
	PrincipalID string `json:"principal_id"`
	Profile     string `json:"profile"`
	RecoveryKey string `json:"recovery_key"`
	KeyID       string `json:"key_id"`
}

// RecoverResult is returned by RecoverAdmin with the rotated recovery key (R14).
type RecoverResult struct {
	PrincipalID    string `json:"principal_id"`
	NewRecoveryKey string `json:"new_recovery_key"`
}

// Service manages principals, profiles, RBAC bindings, sessions, and break-glass recovery.
type Service interface {
	IsInitialized() (bool, error)
	InitAdmin(userID, profile string) (InitResult, error)
	RecoverAdmin(userID, recoveryKey string, daemonRunning bool) (RecoverResult, error)
	Profile() (string, error)
	AllowSelfApproval() (bool, error)
	Login(userID string) (token string, sess Session, err error)
	Logout(token string) error
	VerifyToken(token string) (Session, error)
	CheckRole(principalID string, minRole Role, scopeType, scopeID string) (bool, error)
	CanApprove(approverID string, initiatorIDs ...string) (allowed bool, selfApproved bool, err error)
	AddUser(actorID, userID, displayName string, role Role) error
	RemoveUser(actorID, userID string) error
	ListUsers() ([]Principal, error)
	GrantRole(actorID, userID string, role Role, scopeType, scopeID string) error
	RevokeRole(actorID, userID string, role Role, scopeType, scopeID string) error
	LinkExternalID(actorID, userID, provider, externalID string) error
	ResolveExternalID(provider, externalID string) (string, error)
	EnsureServicePrincipal(serviceID string) error
	IsServiceID(id string) bool
	GetPrincipal(userID string) (*Principal, error)
}
