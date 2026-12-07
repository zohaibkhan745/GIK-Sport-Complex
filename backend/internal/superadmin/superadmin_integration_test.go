//go:build integration

package superadmin_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/database"
	"giki-sports-backend/internal/superadmin"
	"giki-sports-backend/internal/user"
)

func setupSuperAdminDisposableDB(t *testing.T) (*pgxpool.Pool, func()) {
	t.Helper()

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	adminCfg := cfg.DB
	adminCfg.Name = "postgres"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminPool, err := database.NewPool(ctx, adminCfg)
	if err != nil {
		t.Fatalf("failed to connect to admin postgres DB: %v", err)
	}

	dbName := fmt.Sprintf("giki_sports_disposable_superadmin_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %q OWNER %q;`, dbName, cfg.DB.User)); err != nil {
		adminPool.Close()
		t.Fatalf("failed to create disposable DB %s: %v", dbName, err)
	}

	dispCfg := cfg.DB
	dispCfg.Name = dbName

	sqlDB, err := database.NewSQLDB(ctx, dispCfg)
	if err != nil {
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to open disposable sql.DB: %v", err)
	}

	migrationsDir := filepath.Join("..", "..", "migrations")
	runner, err := database.NewMigrationRunnerFromDir(sqlDB, migrationsDir)
	if err != nil {
		_ = sqlDB.Close()
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to create migration runner: %v", err)
	}
	if _, err := runner.Up(ctx); err != nil {
		_ = sqlDB.Close()
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to run migrations: %v", err)
	}
	_ = sqlDB.Close()

	pool, err := database.NewPool(ctx, dispCfg)
	if err != nil {
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to connect pool to disposable DB: %v", err)
	}

	cleanup := func() {
		pool.Close()
		cCtx, cCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cCancel()
		_, _ = adminPool.Exec(cCtx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
	}

	return pool, cleanup
}

func TestSuperAdminIntegration_DirectorLifecycleRoleGuardsAndSessionRevocation(t *testing.T) {
	pool, cleanup := setupSuperAdminDisposableDB(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Seed one active super_admin
	adminID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO giki_sports.users (id, email, display_name, password_hash, status)
		VALUES ($1, 'root.admin@giki.edu.pk', 'Root Admin', '$argon2id$stub', 'active');
	`, adminID); err != nil {
		t.Fatalf("failed to seed super_admin: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO giki_sports.user_roles (user_id, role) VALUES ($1, 'super_admin');`, adminID); err != nil {
		t.Fatalf("failed to assign super_admin role: %v", err)
	}

	repo := user.NewRepository(pool)
	svc := superadmin.NewService(repo)
	audit := user.AdminAuditContext{ActorID: adminID, IPAddress: "127.0.0.1", UserAgent: "GoIntegrationTest"}

	// 1. Provision a sports_director
	director, err := svc.CreateDirector(ctx, "director.int@giki.edu.pk", "Sports Director", "DirectorPass123!", audit)
	if err != nil {
		t.Fatalf("CreateDirector failed: %v", err)
	}

	// Create active session for director to test session revocation upon role edit / suspension
	if _, err := pool.Exec(ctx, `
		INSERT INTO giki_sports.sessions (user_id, token_hash, absolute_expires_at)
		VALUES ($1, 'hash_director_sess_1', now() + INTERVAL '4 hours');
	`, director.ID); err != nil {
		t.Fatalf("failed to seed session: %v", err)
	}

	// 2. Replace roles (sports_director -> cashier + student) and verify active session is revoked
	roleRes, err := svc.UpdateUserRoles(ctx, director.ID, []user.Role{user.RoleCashier, user.RoleStudent}, audit)
	if err != nil {
		t.Fatalf("UpdateUserRoles failed: %v", err)
	}
	if roleRes.RevokedCount != 1 {
		t.Fatalf("expected 1 revoked session on role change, got %d", roleRes.RevokedCount)
	}

	// 3. Last super_admin cannot demote or deactivate self
	if _, err := svc.UpdateUserRoles(ctx, adminID, []user.Role{user.RoleStudent}, audit); !errors.Is(err, user.ErrSelfModificationForbidden) {
		t.Fatalf("expected ErrSelfModificationForbidden, got %v", err)
	}
	if _, err := svc.UpdateUserStatus(ctx, adminID, user.StatusInactive, audit); !errors.Is(err, user.ErrSelfModificationForbidden) {
		t.Fatalf("expected ErrSelfModificationForbidden on self-deactivation, got %v", err)
	}

	// 4. Deactivate director and verify audit log records exist
	deactivated, err := svc.UpdateUserStatus(ctx, director.ID, user.StatusInactive, audit)
	if err != nil || deactivated.Status != user.StatusInactive {
		t.Fatalf("UpdateUserStatus failed: res=%+v err=%v", deactivated, err)
	}

	var auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM giki_sports.audit_logs
		WHERE actor_id = $1 AND action IN ('admin.user_create', 'admin.user_roles_update', 'admin.user_status_update');
	`, adminID).Scan(&auditCount); err != nil {
		t.Fatalf("audit query failed: %v", err)
	}
	if auditCount != 3 {
		t.Fatalf("expected 3 audit log records, got %d", auditCount)
	}
}
