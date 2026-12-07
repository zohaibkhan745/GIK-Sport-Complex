package user

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Sentinel errors returned across user model validation and super_admin governance.
var (
	ErrNotFound                  = errors.New("user not found")
	ErrInvalidRole               = errors.New("invalid or unsupported role")
	ErrInvalidStatus             = errors.New("invalid account status")
	ErrRolesRequired             = errors.New("at least one valid role is required")
	ErrSelfModificationForbidden = errors.New("cannot remove your own super_admin role or deactivate your own account")
	ErrLastSuperAdminForbidden   = errors.New("cannot demote or deactivate the last active super_admin")
)

// NotFoundError provides structured error context when a user lookup by email or ID fails.
type NotFoundError struct {
	Identifier string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("user %q not found", e.Identifier)
}

func (e *NotFoundError) Is(target error) bool {
	return target == ErrNotFound
}

// AccountStatus represents the operational state of a user account.
type AccountStatus string

const (
	StatusActive   AccountStatus = "active"
	StatusInactive AccountStatus = "inactive"
)

// Role represents an authorization role in the sports complex management system.
type Role string

const (
	RoleStudent        Role = "student"
	RoleFaculty        Role = "faculty"
	RoleCashier        Role = "cashier"
	RoleSportsDirector Role = "sports_director"
	RoleSuperAdmin     Role = "super_admin"
)

// IsValidRole returns true when role matches one of the database-constrained system roles.
func IsValidRole(role Role) bool {
	switch role {
	case RoleStudent, RoleFaculty, RoleCashier, RoleSportsDirector, RoleSuperAdmin:
		return true
	default:
		return false
	}
}

// IsValidStatus returns true when status is either 'active' or 'inactive'.
func IsValidStatus(status AccountStatus) bool {
	return status == StatusActive || status == StatusInactive
}

// NormalizeAndValidateRoles trims, validates, deduplicates, and deterministically sorts role assignments.
func NormalizeAndValidateRoles(roles []Role) ([]Role, error) {
	if len(roles) == 0 {
		return nil, ErrRolesRequired
	}
	seen := make(map[Role]struct{}, len(roles))
	out := make([]Role, 0, len(roles))
	for _, r := range roles {
		norm := Role(strings.ToLower(strings.TrimSpace(string(r))))
		if !IsValidRole(norm) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidRole, r)
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil, ErrRolesRequired
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// User represents the standard domain read model for an account.
// It includes user identity, normalized email, display name, account status, and assigned roles.
//
// CREDENTIAL SEPARATION:
// User strictly excludes sensitive credential fields (such as PasswordHash) to prevent
// accidental exposure across application layers, logs, or future HTTP profile serialization.
type User struct {
	ID          uuid.UUID     `json:"id"`
	Email       string        `json:"email"`
	DisplayName string        `json:"displayName"`
	Status      AccountStatus `json:"status"`
	Roles       []Role        `json:"roles"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
}

// UserCredentials represents a narrowly scoped internal credential read model
// designed exclusively for authentication and credential verification workflows.
//
// CREDENTIAL SAFETY GUARANTEES:
// 1. PasswordHash is tagged with `json:"-"` so it is omitted if serialized to JSON.
// 2. String() and GoString() mask the password hash with "[REDACTED]" to prevent
//    credential leakage in standard fmt logging, stack traces, or debug statements.
type UserCredentials struct {
	User         User
	PasswordHash string `json:"-"`
}

// String implements fmt.Stringer to prevent leaking the password hash during routine formatting.
func (u UserCredentials) String() string {
	return fmt.Sprintf("UserCredentials{ID: %s, Email: %q, PasswordHash: [REDACTED]}", u.User.ID, u.User.Email)
}

// GoString implements fmt.GoStringer to prevent leaking the password hash in %#v printouts.
func (u UserCredentials) GoString() string {
	return fmt.Sprintf("user.UserCredentials{ID: %s, Email: %q, PasswordHash: \"[REDACTED]\"}", u.User.ID, u.User.Email)
}

// NormalizeEmail normalizes an email address by trimming whitespace and lowercasing.
// This matches the database functional unique index: LOWER(TRIM(email)).
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
