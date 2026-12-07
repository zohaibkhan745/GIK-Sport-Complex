package user

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrEmailTaken is returned when a new account is created with an email address
// that is already registered (matches the uq_users_email_lower unique index).
var ErrEmailTaken = errors.New("user: email already registered")

// pgUniqueViolation is the PostgreSQL SQLSTATE code for unique_violation.
const pgUniqueViolation = "23505"

// CreateWithRole creates a new active user account with exactly one role.
//
// The users row and its user_roles row are written in a single transaction, so an
// account can never exist without its role. The email is stored normalized
// (trimmed and lowercased). passwordHash must already be an encoded Argon2id hash;
// this method never sees or stores a plaintext password.
//
// Returns ErrEmailTaken if the normalized email already exists.
func (r *PostgresRepository) CreateWithRole(ctx context.Context, email, displayName, passwordHash string, role Role) (*User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin user creation transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	u, err := insertUserWithRolesTx(ctx, tx, email, displayName, passwordHash, []Role{role})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit user creation: %w", err)
	}
	return u, nil
}

func insertUserWithRolesTx(ctx context.Context, tx pgx.Tx, email, displayName, passwordHash string, roles []Role) (*User, error) {
	normalized := NormalizeEmail(email)
	validRoles, err := NormalizeAndValidateRoles(roles)
	if err != nil {
		return nil, err
	}

	const insertUserSQL = `
		INSERT INTO giki_sports.users (email, display_name, password_hash, status)
		VALUES ($1, $2, $3, 'active')
		RETURNING id, created_at, updated_at;
	`

	u := &User{
		Email:       normalized,
		DisplayName: displayName,
		Status:      StatusActive,
		Roles:       validRoles,
	}

	if err := tx.QueryRow(ctx, insertUserSQL, normalized, displayName, passwordHash).Scan(&u.ID, &u.CreatedAt, &u.UpdatedAt); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return nil, ErrEmailTaken
		}
		return nil, fmt.Errorf("failed to insert user: %w", err)
	}

	const insertRoleSQL = `
		INSERT INTO giki_sports.user_roles (user_id, role)
		VALUES ($1, $2);
	`
	for _, role := range validRoles {
		if _, err := tx.Exec(ctx, insertRoleSQL, u.ID, string(role)); err != nil {
			return nil, fmt.Errorf("failed to insert user role %s: %w", role, err)
		}
	}

	return u, nil
}
