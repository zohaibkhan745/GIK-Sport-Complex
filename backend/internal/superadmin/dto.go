package superadmin

import (
	"time"

	"giki-sports-backend/internal/user"
)

// ManagedUserDTO serializes user identity, status, and roles without any credential fields.
type ManagedUserDTO struct {
	ID          string   `json:"id"`
	Email       string   `json:"email"`
	DisplayName string   `json:"displayName"`
	Status      string   `json:"status"`
	Roles       []string `json:"roles"`
	CreatedAt   string   `json:"createdAt"`
	UpdatedAt   string   `json:"updatedAt"`
}

// ListUsersResponse represents GET /api/super-admin/users and GET /api/super-admin/directors.
type ListUsersResponse struct {
	Users []ManagedUserDTO `json:"users"`
}

// CreateDirectorRequest defines the JSON payload for POST /api/super-admin/directors.
type CreateDirectorRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

// CreateUserRequest defines the JSON payload for POST /api/super-admin/users.
type CreateUserRequest struct {
	Email       string   `json:"email"`
	DisplayName string   `json:"displayName"`
	Password    string   `json:"password"`
	Roles       []string `json:"roles"`
}

// UpdateRolesRequest defines the JSON payload for PUT /api/super-admin/users/:id/roles.
type UpdateRolesRequest struct {
	Roles []string `json:"roles"`
}

// UpdateStatusRequest defines the JSON payload for PATCH /api/super-admin/users/:id/status.
type UpdateStatusRequest struct {
	Status string `json:"status"`
}

// RoleUpdateResponse represents the result of PUT /api/super-admin/users/:id/roles.
type RoleUpdateResponse struct {
	User            ManagedUserDTO `json:"user"`
	PreviousRoles   []string       `json:"previousRoles"`
	SessionsRevoked int64          `json:"sessionsRevoked"`
}

// ErrorResponse represents a standardized JSON error payload.
type ErrorResponse struct {
	Error string `json:"error"`
}

func toManagedUserDTO(u user.User) ManagedUserDTO {
	roles := make([]string, 0, len(u.Roles))
	for _, r := range u.Roles {
		roles = append(roles, string(r))
	}
	return ManagedUserDTO{
		ID:          u.ID.String(),
		Email:       u.Email,
		DisplayName: u.DisplayName,
		Status:      string(u.Status),
		Roles:       roles,
		CreatedAt:   u.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:   u.UpdatedAt.UTC().Format(time.RFC3339),
	}
}
