package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ListUsersFilter bounds and filters administrative user queries.
type ListUsersFilter struct {
	Role   Role
	Status AccountStatus
	Search string
	Limit  int
}

// AdminAuditContext captures actor metadata for audit_logs entries on user/role mutations.
type AdminAuditContext struct {
	ActorID   uuid.UUID
	IPAddress string
	UserAgent string
}

// CreateManagedUserParams specifies parameters for super_admin-provisioned accounts.
type CreateManagedUserParams struct {
	Email        string
	DisplayName  string
	PasswordHash string
	Roles        []Role
	Audit        AdminAuditContext
}

// UpdateUserRolesParams specifies parameters for replacing a user's assigned roles.
type UpdateUserRolesParams struct {
	TargetUserID uuid.UUID
	Roles        []Role
	Audit        AdminAuditContext
}

// UpdateUserRolesResult reports the updated user alongside previous role assignments.
type UpdateUserRolesResult struct {
	User          *User
	PreviousRoles []Role
	RevokedCount  int64
}

// UpdateUserStatusParams specifies parameters for toggling a user account active/inactive.
type UpdateUserStatusParams struct {
	TargetUserID uuid.UUID
	Status       AccountStatus
	Audit        AdminAuditContext
}

// ListUsers retrieves users with all of their assigned roles using optional role, status, and search filters.
func (r *PostgresRepository) ListUsers(ctx context.Context, filter ListUsersFilter) ([]User, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}

	roleArg := strings.ToLower(strings.TrimSpace(string(filter.Role)))
	if roleArg != "" && !IsValidRole(Role(roleArg)) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidRole, filter.Role)
	}
	statusArg := strings.ToLower(strings.TrimSpace(string(filter.Status)))
	if statusArg != "" && !IsValidStatus(AccountStatus(statusArg)) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidStatus, filter.Status)
	}
	searchArg := strings.TrimSpace(filter.Search)

	const listSQL = `
		WITH matched_users AS (
			SELECT u.id, u.email, u.display_name, u.status, u.created_at, u.updated_at
			FROM giki_sports.users u
			WHERE ($1 = '' OR EXISTS (
				SELECT 1 FROM giki_sports.user_roles ur
				WHERE ur.user_id = u.id AND ur.role = $1
			))
			  AND ($2 = '' OR u.status = $2)
			  AND ($3 = '' OR u.email ILIKE '%' || $3 || '%' OR u.display_name ILIKE '%' || $3 || '%')
			ORDER BY u.created_at DESC, u.id ASC
			LIMIT $4
		)
		SELECT m.id, m.email, m.display_name, m.status, m.created_at, m.updated_at, r.role
		FROM matched_users m
		LEFT JOIN giki_sports.user_roles r ON m.id = r.user_id
		ORDER BY m.created_at DESC, m.id ASC, r.role ASC;
	`

	rows, err := r.pool.Query(ctx, listSQL, roleArg, statusArg, searchArg, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list users: %w", err)
	}
	defer rows.Close()

	users := make([]User, 0)
	indexByID := make(map[uuid.UUID]int)
	for rows.Next() {
		var (
			id          uuid.UUID
			email       string
			displayName string
			statusStr   string
			createdAt   time.Time
			updatedAt   time.Time
			roleStr     *string
		)
		if err := rows.Scan(&id, &email, &displayName, &statusStr, &createdAt, &updatedAt, &roleStr); err != nil {
			return nil, fmt.Errorf("failed to scan user row: %w", err)
		}

		idx, exists := indexByID[id]
		if !exists {
			users = append(users, User{
				ID:          id,
				Email:       email,
				DisplayName: displayName,
				Status:      AccountStatus(statusStr),
				Roles:       make([]Role, 0),
				CreatedAt:   createdAt,
				UpdatedAt:   updatedAt,
			})
			idx = len(users) - 1
			indexByID[id] = idx
		}
		if roleStr != nil && *roleStr != "" {
			users[idx].Roles = append(users[idx].Roles, Role(*roleStr))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("user list rows iteration error: %w", err)
	}
	return users, nil
}

// CreateManagedUser atomically provisions an administrative or staff account with specified roles and audit log.
func (r *PostgresRepository) CreateManagedUser(ctx context.Context, params CreateManagedUserParams) (*User, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("failed to begin managed user creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	u, err := insertUserWithRolesTx(ctx, tx, params.Email, params.DisplayName, params.PasswordHash, params.Roles)
	if err != nil {
		return nil, err
	}

	if params.Audit.ActorID != uuid.Nil {
		if err := insertAdminAuditTx(ctx, tx, params.Audit, "admin.user_create", u.ID, map[string]any{
			"email": u.Email,
			"roles": rolesToStrings(u.Roles),
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit managed user creation: %w", err)
	}
	return u, nil
}

// UpdateUserRoles atomically replaces a user's roles, enforces self/last-super_admin guards,
// revokes active sessions if any role was removed, and appends an audit_logs entry.
func (r *PostgresRepository) UpdateUserRoles(ctx context.Context, params UpdateUserRolesParams) (*UpdateUserRolesResult, error) {
	newRoles, err := NormalizeAndValidateRoles(params.Roles)
	if err != nil {
		return nil, err
	}
	if params.TargetUserID == uuid.Nil {
		return nil, &NotFoundError{Identifier: uuid.Nil.String()}
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("failed to begin role update transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	u, err := lockUserAndRolesTx(ctx, tx, params.TargetUserID)
	if err != nil {
		return nil, err
	}

	prevHasSuper := containsRole(u.Roles, RoleSuperAdmin)
	newHasSuper := containsRole(newRoles, RoleSuperAdmin)
	if prevHasSuper && !newHasSuper {
		if params.Audit.ActorID != uuid.Nil && params.Audit.ActorID == params.TargetUserID {
			return nil, ErrSelfModificationForbidden
		}
		if err := ensureAnotherActiveSuperAdminTx(ctx, tx, params.TargetUserID); err != nil {
			return nil, err
		}
	}

	previousRoles := append([]Role(nil), u.Roles...)
	if _, err := tx.Exec(ctx, `DELETE FROM giki_sports.user_roles WHERE user_id = $1;`, params.TargetUserID); err != nil {
		return nil, fmt.Errorf("failed to clear user roles: %w", err)
	}
	for _, role := range newRoles {
		if _, err := tx.Exec(ctx, `INSERT INTO giki_sports.user_roles (user_id, role) VALUES ($1, $2);`, params.TargetUserID, string(role)); err != nil {
			return nil, fmt.Errorf("failed to insert role %s: %w", role, err)
		}
	}

	if err := tx.QueryRow(ctx, `
		UPDATE giki_sports.users
		SET updated_at = GREATEST(now(), created_at)
		WHERE id = $1
		RETURNING updated_at;
	`, params.TargetUserID).Scan(&u.UpdatedAt); err != nil {
		return nil, fmt.Errorf("failed to bump user updated_at: %w", err)
	}

	var revokedCount int64
	if !rolesEqual(previousRoles, newRoles) {
		revokedCount, err = revokeActiveSessionsTx(ctx, tx, params.TargetUserID)
		if err != nil {
			return nil, err
		}
	}

	if params.Audit.ActorID != uuid.Nil {
		if err := insertAdminAuditTx(ctx, tx, params.Audit, "admin.user_roles_update", params.TargetUserID, map[string]any{
			"previous_roles":   rolesToStrings(previousRoles),
			"new_roles":        rolesToStrings(newRoles),
			"sessions_revoked": revokedCount,
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit role update: %w", err)
	}

	u.Roles = newRoles
	return &UpdateUserRolesResult{
		User:          u,
		PreviousRoles: previousRoles,
		RevokedCount:  revokedCount,
	}, nil
}

// UpdateUserStatus atomically updates a user's active/inactive status, enforces self/last-super_admin guards,
// immediately revokes active sessions upon deactivation, and appends an audit_logs entry.
func (r *PostgresRepository) UpdateUserStatus(ctx context.Context, params UpdateUserStatusParams) (*User, error) {
	if !IsValidStatus(params.Status) {
		return nil, ErrInvalidStatus
	}
	if params.TargetUserID == uuid.Nil {
		return nil, &NotFoundError{Identifier: uuid.Nil.String()}
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("failed to begin status update transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	u, err := lockUserAndRolesTx(ctx, tx, params.TargetUserID)
	if err != nil {
		return nil, err
	}

	if params.Status == StatusInactive {
		if params.Audit.ActorID != uuid.Nil && params.Audit.ActorID == params.TargetUserID {
			return nil, ErrSelfModificationForbidden
		}
		if containsRole(u.Roles, RoleSuperAdmin) && u.Status == StatusActive {
			if err := ensureAnotherActiveSuperAdminTx(ctx, tx, params.TargetUserID); err != nil {
				return nil, err
			}
		}
	}

	prevStatus := u.Status
	if err := tx.QueryRow(ctx, `
		UPDATE giki_sports.users
		SET status = $2, updated_at = GREATEST(now(), created_at)
		WHERE id = $1
		RETURNING updated_at;
	`, params.TargetUserID, string(params.Status)).Scan(&u.UpdatedAt); err != nil {
		return nil, fmt.Errorf("failed to update user status: %w", err)
	}
	u.Status = params.Status

	var revokedCount int64
	if params.Status == StatusInactive {
		revokedCount, err = revokeActiveSessionsTx(ctx, tx, params.TargetUserID)
		if err != nil {
			return nil, err
		}
	}

	if params.Audit.ActorID != uuid.Nil {
		if err := insertAdminAuditTx(ctx, tx, params.Audit, "admin.user_status_update", params.TargetUserID, map[string]any{
			"previous_status":  string(prevStatus),
			"new_status":       string(params.Status),
			"sessions_revoked": revokedCount,
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit status update: %w", err)
	}
	return u, nil
}

func lockUserAndRolesTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (*User, error) {
	var u User
	var statusStr string
	err := tx.QueryRow(ctx, `
		SELECT id, email, display_name, status, created_at, updated_at
		FROM giki_sports.users
		WHERE id = $1
		FOR UPDATE;
	`, userID).Scan(&u.ID, &u.Email, &u.DisplayName, &statusStr, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &NotFoundError{Identifier: userID.String()}
		}
		return nil, fmt.Errorf("failed to lock user row: %w", err)
	}
	u.Status = AccountStatus(statusStr)

	rows, err := tx.Query(ctx, `
		SELECT role FROM giki_sports.user_roles WHERE user_id = $1 ORDER BY role ASC;
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load user roles: %w", err)
	}
	defer rows.Close()

	u.Roles = make([]Role, 0)
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, fmt.Errorf("failed scanning role: %w", err)
		}
		u.Roles = append(u.Roles, Role(r))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating roles: %w", err)
	}
	return &u, nil
}

func ensureAnotherActiveSuperAdminTx(ctx context.Context, tx pgx.Tx, excludingUserID uuid.UUID) error {
	var otherCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(DISTINCT u.id)
		FROM giki_sports.users u
		INNER JOIN giki_sports.user_roles r ON u.id = r.user_id
		WHERE u.id <> $1
		  AND u.status = 'active'
		  AND r.role = 'super_admin';
	`, excludingUserID).Scan(&otherCount); err != nil {
		return fmt.Errorf("failed checking active super_admin count: %w", err)
	}
	if otherCount == 0 {
		return ErrLastSuperAdminForbidden
	}
	return nil
}

func revokeActiveSessionsTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (int64, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE giki_sports.sessions
		SET revoked_at = GREATEST(now(), created_at)
		WHERE user_id = $1 AND revoked_at IS NULL;
	`, userID)
	if err != nil {
		return 0, fmt.Errorf("failed revoking active user sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}

func insertAdminAuditTx(ctx context.Context, tx pgx.Tx, audit AdminAuditContext, action string, targetID uuid.UUID, details map[string]any) error {
	detailsBytes, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("failed marshaling audit details: %w", err)
	}
	var ipVal any
	if ip := strings.TrimSpace(audit.IPAddress); ip != "" {
		if len(ip) > 45 {
			ip = ip[:45]
		}
		ipVal = ip
	}
	var uaVal any
	if ua := strings.TrimSpace(audit.UserAgent); ua != "" {
		uaVal = ua
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO giki_sports.audit_logs (actor_id, action, target_type, target_id, details, ip_address, user_agent, status)
		VALUES ($1, $2, 'user', $3, $4, $5, $6, 'SUCCESS');
	`, audit.ActorID, action, targetID, string(detailsBytes), ipVal, uaVal); err != nil {
		return fmt.Errorf("failed inserting user admin audit log: %w", err)
	}
	return nil
}

func containsRole(roles []Role, target Role) bool {
	for _, r := range roles {
		if r == target {
			return true
		}
	}
	return false
}

func rolesEqual(a, b []Role) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func rolesToStrings(roles []Role) []string {
	out := make([]string, 0, len(roles))
	for _, r := range roles {
		out = append(out, string(r))
	}
	return out
}
