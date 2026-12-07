package superadmin

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"giki-sports-backend/internal/auth"
	"giki-sports-backend/internal/user"
)

const (
	maxEmailLength       = 255
	minDisplayNameRunes  = 2
	maxDisplayNameRunes  = 100
	minPasswordLength    = 8
	maxPasswordLength    = 1024
)

// ValidationError describes user-facing input validation errors for super_admin operations.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// UserAdminRepository defines the persistence contract required for super_admin user and role governance.
type UserAdminRepository interface {
	ListUsers(ctx context.Context, filter user.ListUsersFilter) ([]user.User, error)
	CreateManagedUser(ctx context.Context, params user.CreateManagedUserParams) (*user.User, error)
	UpdateUserRoles(ctx context.Context, params user.UpdateUserRolesParams) (*user.UpdateUserRolesResult, error)
	UpdateUserStatus(ctx context.Context, params user.UpdateUserStatusParams) (*user.User, error)
}

// Service implements domain validation, password hashing, and super_admin governance workflows.
type Service struct {
	repo   UserAdminRepository
	hashFn func(password string) (string, error)
}

// NewService creates a superadmin Service backed by UserAdminRepository and Argon2id hashing.
func NewService(repo UserAdminRepository) *Service {
	return &Service{
		repo:   repo,
		hashFn: auth.Hash,
	}
}

// ListUsers returns managed users filtered by optional role, status, and substring query.
func (s *Service) ListUsers(ctx context.Context, filter user.ListUsersFilter) ([]user.User, error) {
	return s.repo.ListUsers(ctx, filter)
}

// CreateDirector provisions an active account with the sports_director role.
func (s *Service) CreateDirector(ctx context.Context, email, displayName, password string, audit user.AdminAuditContext) (*user.User, error) {
	return s.CreateUser(ctx, email, displayName, password, []user.Role{user.RoleSportsDirector}, audit)
}

// CreateUser validates credentials/roles, hashes the password via Argon2id, and creates the account atomically.
func (s *Service) CreateUser(ctx context.Context, email, displayName, password string, roles []user.Role, audit user.AdminAuditContext) (*user.User, error) {
	normEmail, err := validateEmail(email)
	if err != nil {
		return nil, err
	}
	cleanName, err := validateDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	if err := validatePassword(password); err != nil {
		return nil, err
	}
	validRoles, err := user.NormalizeAndValidateRoles(roles)
	if err != nil {
		return nil, err
	}

	hash, err := s.hashFn(password)
	if err != nil {
		return nil, fmt.Errorf("failed to hash account password: %w", err)
	}

	return s.repo.CreateManagedUser(ctx, user.CreateManagedUserParams{
		Email:        normEmail,
		DisplayName:  cleanName,
		PasswordHash: hash,
		Roles:        validRoles,
		Audit:        audit,
	})
}

// UpdateUserRoles replaces targetUserID's role assignments with atomic audit logging and session revocation.
func (s *Service) UpdateUserRoles(ctx context.Context, targetUserID uuid.UUID, roles []user.Role, audit user.AdminAuditContext) (*user.UpdateUserRolesResult, error) {
	if targetUserID == uuid.Nil {
		return nil, &user.NotFoundError{Identifier: uuid.Nil.String()}
	}
	validRoles, err := user.NormalizeAndValidateRoles(roles)
	if err != nil {
		return nil, err
	}
	return s.repo.UpdateUserRoles(ctx, user.UpdateUserRolesParams{
		TargetUserID: targetUserID,
		Roles:        validRoles,
		Audit:        audit,
	})
}

// UpdateUserStatus toggles targetUserID between 'active' and 'inactive'.
func (s *Service) UpdateUserStatus(ctx context.Context, targetUserID uuid.UUID, status user.AccountStatus, audit user.AdminAuditContext) (*user.User, error) {
	if targetUserID == uuid.Nil {
		return nil, &user.NotFoundError{Identifier: uuid.Nil.String()}
	}
	normStatus := user.AccountStatus(strings.ToLower(strings.TrimSpace(string(status))))
	if !user.IsValidStatus(normStatus) {
		return nil, user.ErrInvalidStatus
	}
	return s.repo.UpdateUserStatus(ctx, user.UpdateUserStatusParams{
		TargetUserID: targetUserID,
		Status:       normStatus,
		Audit:        audit,
	})
}

func validateEmail(raw string) (string, error) {
	norm := user.NormalizeEmail(raw)
	if norm == "" {
		return "", &ValidationError{Message: "email address is required"}
	}
	if len(norm) > maxEmailLength {
		return "", &ValidationError{Message: "email address is too long"}
	}
	for _, r := range norm {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", &ValidationError{Message: "email address contains invalid characters"}
		}
	}
	parsed, err := mail.ParseAddress(norm)
	if err != nil || parsed.Address != norm {
		return "", &ValidationError{Message: "please provide a valid email address"}
	}
	return norm, nil
}

func validateDisplayName(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	count := utf8.RuneCountInString(clean)
	if count < minDisplayNameRunes || count > maxDisplayNameRunes {
		return "", &ValidationError{Message: "displayName must be between 2 and 100 characters"}
	}
	for _, r := range clean {
		if unicode.IsControl(r) {
			return "", &ValidationError{Message: "displayName contains invalid control characters"}
		}
	}
	return clean, nil
}

func validatePassword(password string) error {
	if len(password) < minPasswordLength {
		return &ValidationError{Message: "password must be at least 8 characters long"}
	}
	if len(password) > maxPasswordLength {
		return &ValidationError{Message: "password exceeds maximum allowed length"}
	}
	return nil
}
