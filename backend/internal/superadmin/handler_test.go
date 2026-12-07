package superadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/user"
)

type fakeAdminRepo struct {
	listFn   func(ctx context.Context, filter user.ListUsersFilter) ([]user.User, error)
	createFn func(ctx context.Context, params user.CreateManagedUserParams) (*user.User, error)
	rolesFn  func(ctx context.Context, params user.UpdateUserRolesParams) (*user.UpdateUserRolesResult, error)
	statusFn func(ctx context.Context, params user.UpdateUserStatusParams) (*user.User, error)
}

func (f *fakeAdminRepo) ListUsers(ctx context.Context, filter user.ListUsersFilter) ([]user.User, error) {
	if f.listFn != nil {
		return f.listFn(ctx, filter)
	}
	return []user.User{}, nil
}

func (f *fakeAdminRepo) CreateManagedUser(ctx context.Context, params user.CreateManagedUserParams) (*user.User, error) {
	if f.createFn != nil {
		return f.createFn(ctx, params)
	}
	return nil, errors.New("not configured")
}

func (f *fakeAdminRepo) UpdateUserRoles(ctx context.Context, params user.UpdateUserRolesParams) (*user.UpdateUserRolesResult, error) {
	if f.rolesFn != nil {
		return f.rolesFn(ctx, params)
	}
	return nil, errors.New("not configured")
}

func (f *fakeAdminRepo) UpdateUserStatus(ctx context.Context, params user.UpdateUserStatusParams) (*user.User, error) {
	if f.statusFn != nil {
		return f.statusFn(ctx, params)
	}
	return nil, errors.New("not configured")
}

func newSuperAdminTestApp(repo UserAdminRepository, principalUser *user.User) *fiber.App {
	app := fiber.New()
	if principalUser != nil {
		app.Use(func(c *fiber.Ctx) error {
			authentication.SetPrincipalForTest(c, &authentication.AuthenticatedPrincipal{
				User:    principalUser,
				Session: &session.Session{ID: uuid.New(), UserID: principalUser.ID},
			})
			return c.Next()
		})
	}
	passOrigin := func(c *fiber.Ctx) error { return c.Next() }
	requireAuth := func(c *fiber.Ctx) error {
		if _, ok := authentication.GetPrincipal(c); !ok {
			return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized"})
		}
		return c.Next()
	}

	svc := NewService(repo)
	svc.hashFn = func(pw string) (string, error) { return "$argon2id$stub$" + pw, nil }

	h := NewHandler(svc, 2*time.Second)
	h.RegisterRoutes(app.Group("/api"), passOrigin, requireAuth, authentication.RequireAnyRole(user.RoleSuperAdmin))
	return app
}

func TestHandler_SuperAdminGovernance(t *testing.T) {
	superAdmin := &user.User{ID: uuid.New(), Email: "root@giki.edu.pk", Roles: []user.Role{user.RoleSuperAdmin}}

	t.Run("non-super_admin roles including sports_director receive 403 Forbidden", func(t *testing.T) {
		repo := &fakeAdminRepo{}
		for _, r := range []user.Role{user.RoleStudent, user.RoleFaculty, user.RoleCashier, user.RoleSportsDirector} {
			app := newSuperAdminTestApp(repo, &user.User{ID: uuid.New(), Roles: []user.Role{r}})
			req := httptest.NewRequest(http.MethodGet, "/api/super-admin/directors", nil)
			resp, _ := app.Test(req, 2000)
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("role %s should get 403 on super-admin route, got %d", r, resp.StatusCode)
			}
		}
	})

	t.Run("create director hashes password, assigns sports_director role, and omits hash", func(t *testing.T) {
		var captured user.CreateManagedUserParams
		repo := &fakeAdminRepo{
			createFn: func(ctx context.Context, params user.CreateManagedUserParams) (*user.User, error) {
				captured = params
				now := time.Now().UTC()
				return &user.User{
					ID:          uuid.New(),
					Email:       params.Email,
					DisplayName: params.DisplayName,
					Status:      user.StatusActive,
					Roles:       params.Roles,
					CreatedAt:   now,
					UpdatedAt:   now,
				}, nil
			},
		}

		app := newSuperAdminTestApp(repo, superAdmin)
		body := `{"email":"New.Director@GIKI.edu.pk","displayName":"Dr. Khan","password":"StrongPassword123!"}`
		req := httptest.NewRequest(http.MethodPost, "/api/super-admin/directors", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 2000)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
		}
		if captured.Email != "new.director@giki.edu.pk" || len(captured.Roles) != 1 || captured.Roles[0] != user.RoleSportsDirector {
			t.Errorf("unexpected repository params: %+v", captured)
		}
		if !strings.HasPrefix(captured.PasswordHash, "$argon2id$") {
			t.Errorf("expected hashed password, got %q", captured.PasswordHash)
		}

		var out ManagedUserDTO
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if len(out.Roles) != 1 || out.Roles[0] != "sports_director" {
			t.Errorf("unexpected response DTO: %+v", out)
		}
	})

	t.Run("update roles returns previous roles and revoked session count", func(t *testing.T) {
		targetID := uuid.New()
		repo := &fakeAdminRepo{
			rolesFn: func(ctx context.Context, params user.UpdateUserRolesParams) (*user.UpdateUserRolesResult, error) {
				now := time.Now().UTC()
				return &user.UpdateUserRolesResult{
					User: &user.User{
						ID:          params.TargetUserID,
						Email:       "staff@giki.edu.pk",
						DisplayName: "Staff Member",
						Status:      user.StatusActive,
						Roles:       params.Roles,
						CreatedAt:   now,
						UpdatedAt:   now,
					},
					PreviousRoles: []user.Role{user.RoleStudent},
					RevokedCount:  2,
				}, nil
			},
		}

		app := newSuperAdminTestApp(repo, superAdmin)
		req := httptest.NewRequest(http.MethodPut, "/api/super-admin/users/"+targetID.String()+"/roles", bytes.NewBufferString(`{"roles":["cashier","sports_director"]}`))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, 2000)
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
		}
		var out RoleUpdateResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if out.SessionsRevoked != 2 || len(out.User.Roles) != 2 {
			t.Errorf("unexpected RoleUpdateResponse: %+v", out)
		}
	})

	t.Run("self demotion and last super_admin protection map to 409 Conflict", func(t *testing.T) {
		targetID := uuid.New()
		for _, tc := range []struct {
			name   string
			err    error
			status int
		}{
			{"self modification", user.ErrSelfModificationForbidden, http.StatusConflict},
			{"last super admin", user.ErrLastSuperAdminForbidden, http.StatusConflict},
			{"missing user", &user.NotFoundError{Identifier: targetID.String()}, http.StatusNotFound},
			{"invalid role", user.ErrInvalidRole, http.StatusBadRequest},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := &fakeAdminRepo{
					rolesFn: func(ctx context.Context, params user.UpdateUserRolesParams) (*user.UpdateUserRolesResult, error) {
						return nil, tc.err
					},
				}
				app := newSuperAdminTestApp(repo, superAdmin)
				req := httptest.NewRequest(http.MethodPut, "/api/super-admin/users/"+targetID.String()+"/roles", bytes.NewBufferString(`{"roles":["student"]}`))
				req.Header.Set("Content-Type", "application/json")
				resp, _ := app.Test(req, 2000)
				resp.Body.Close()
				if resp.StatusCode != tc.status {
					t.Fatalf("expected %d, got %d", tc.status, resp.StatusCode)
				}
			})
		}
	})
}
