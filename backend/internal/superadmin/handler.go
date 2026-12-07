package superadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/user"
)

const (
	maxAdminBodyBytes       = 4096
	createUserMaxConcurrent = 2 // Bound parallel Argon2id key derivations
)

type superAdminService interface {
	ListUsers(ctx context.Context, filter user.ListUsersFilter) ([]user.User, error)
	CreateDirector(ctx context.Context, email, displayName, password string, audit user.AdminAuditContext) (*user.User, error)
	CreateUser(ctx context.Context, email, displayName, password string, roles []user.Role, audit user.AdminAuditContext) (*user.User, error)
	UpdateUserRoles(ctx context.Context, targetUserID uuid.UUID, roles []user.Role, audit user.AdminAuditContext) (*user.UpdateUserRolesResult, error)
	UpdateUserStatus(ctx context.Context, targetUserID uuid.UUID, status user.AccountStatus, audit user.AdminAuditContext) (*user.User, error)
}

// Handler exposes super_admin endpoints for managing directors, staff roles, and account statuses.
type Handler struct {
	service        superAdminService
	queryTimeout   time.Duration
	concurrencySem chan struct{}
}

// NewHandler builds a super_admin Handler with bounded timeouts and Argon2id concurrency limiting.
func NewHandler(service superAdminService, queryTimeout time.Duration) *Handler {
	if queryTimeout <= 0 {
		queryTimeout = 5 * time.Second
	}
	return &Handler{
		service:        service,
		queryTimeout:   queryTimeout,
		concurrencySem: make(chan struct{}, createUserMaxConcurrent),
	}
}

// RegisterRoutes mounts strictly super_admin-protected governance endpoints on router.
func (h *Handler) RegisterRoutes(
	router fiber.Router,
	requireOrigin fiber.Handler,
	requireAuth fiber.Handler,
	requireSuperAdmin fiber.Handler,
) {
	router.Get("/super-admin/users", requireAuth, requireSuperAdmin, h.ListUsers)
	router.Get("/super-admin/directors", requireAuth, requireSuperAdmin, h.ListDirectors)
	router.Post("/super-admin/users", requireOrigin, requireAuth, requireSuperAdmin, h.CreateUser)
	router.Post("/super-admin/directors", requireOrigin, requireAuth, requireSuperAdmin, h.CreateDirector)
	router.Put("/super-admin/users/:id/roles", requireOrigin, requireAuth, requireSuperAdmin, h.UpdateUserRoles)
	router.Patch("/super-admin/users/:id/status", requireOrigin, requireAuth, requireSuperAdmin, h.UpdateUserStatus)
}

// ListUsers handles GET /api/super-admin/users.
func (h *Handler) ListUsers(c *fiber.Ctx) error {
	return h.listWithRoleFilter(c, user.Role(strings.TrimSpace(c.Query("role"))))
}

// ListDirectors handles GET /api/super-admin/directors.
func (h *Handler) ListDirectors(c *fiber.Ctx) error {
	return h.listWithRoleFilter(c, user.RoleSportsDirector)
}

func (h *Handler) listWithRoleFilter(c *fiber.Ctx, roleFilter user.Role) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	limit := 100
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 || parsed > 200 {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "limit must be an integer between 1 and 200"})
		}
		limit = parsed
	}

	filter := user.ListUsersFilter{
		Role:   roleFilter,
		Status: user.AccountStatus(strings.TrimSpace(c.Query("status"))),
		Search: c.Query("search"),
		Limit:  limit,
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	users, err := h.service.ListUsers(ctx, filter)
	if err != nil {
		return mapServiceError(c, err, "listing users")
	}

	dtos := make([]ManagedUserDTO, 0, len(users))
	for _, u := range users {
		dtos = append(dtos, toManagedUserDTO(u))
	}
	return c.Status(fiber.StatusOK).JSON(ListUsersResponse{Users: dtos})
}

// CreateDirector handles POST /api/super-admin/directors (defaults role to sports_director).
func (h *Handler) CreateDirector(c *fiber.Ctx) error {
	var req CreateDirectorRequest
	if !decodeStrictJSON(c, &req) {
		return nil
	}
	return h.provisionUser(c, req.Email, req.DisplayName, req.Password, []user.Role{user.RoleSportsDirector})
}

// CreateUser handles POST /api/super-admin/users with explicit role assignments.
func (h *Handler) CreateUser(c *fiber.Ctx) error {
	var req CreateUserRequest
	if !decodeStrictJSON(c, &req) {
		return nil
	}
	roles := make([]user.Role, 0, len(req.Roles))
	for _, r := range req.Roles {
		roles = append(roles, user.Role(r))
	}
	return h.provisionUser(c, req.Email, req.DisplayName, req.Password, roles)
}

func (h *Handler) provisionUser(c *fiber.Ctx, email, displayName, password string, roles []user.Role) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	audit, ok := extractAuditContext(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	select {
	case h.concurrencySem <- struct{}{}:
		defer func() { <-h.concurrencySem }()
	default:
		c.Set("Retry-After", "1")
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service busy; please retry shortly"})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	created, err := h.service.CreateUser(ctx, email, displayName, password, roles, audit)
	if err != nil {
		return mapServiceError(c, err, "provisioning managed user")
	}

	return c.Status(fiber.StatusCreated).JSON(toManagedUserDTO(*created))
}

// UpdateUserRoles handles PUT /api/super-admin/users/:id/roles.
func (h *Handler) UpdateUserRoles(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	audit, ok := extractAuditContext(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	targetID, err := uuid.Parse(strings.TrimSpace(c.Params("id")))
	if err != nil || targetID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "user id must be a valid UUID"})
	}

	var req UpdateRolesRequest
	if !decodeStrictJSON(c, &req) {
		return nil
	}

	roles := make([]user.Role, 0, len(req.Roles))
	for _, r := range req.Roles {
		roles = append(roles, user.Role(r))
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	res, err := h.service.UpdateUserRoles(ctx, targetID, roles, audit)
	if err != nil {
		return mapServiceError(c, err, "updating user roles")
	}

	prev := make([]string, 0, len(res.PreviousRoles))
	for _, r := range res.PreviousRoles {
		prev = append(prev, string(r))
	}
	return c.Status(fiber.StatusOK).JSON(RoleUpdateResponse{
		User:            toManagedUserDTO(*res.User),
		PreviousRoles:   prev,
		SessionsRevoked: res.RevokedCount,
	})
}

// UpdateUserStatus handles PATCH /api/super-admin/users/:id/status.
func (h *Handler) UpdateUserStatus(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	audit, ok := extractAuditContext(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	targetID, err := uuid.Parse(strings.TrimSpace(c.Params("id")))
	if err != nil || targetID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "user id must be a valid UUID"})
	}

	var req UpdateStatusRequest
	if !decodeStrictJSON(c, &req) {
		return nil
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	updated, err := h.service.UpdateUserStatus(ctx, targetID, user.AccountStatus(req.Status), audit)
	if err != nil {
		return mapServiceError(c, err, "updating user status")
	}

	return c.Status(fiber.StatusOK).JSON(toManagedUserDTO(*updated))
}

func decodeStrictJSON(c *fiber.Ctx, dst any) bool {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Get("Content-Type"))), "application/json") {
		_ = c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{Error: "content type must be application/json"})
		return false
	}
	rawBody := c.Body()
	if len(rawBody) == 0 || len(rawBody) > maxAdminBodyBytes {
		_ = c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "request body must be valid JSON up to 4KB"})
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		_ = c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid JSON request body"})
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		_ = c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid JSON request body"})
		return false
	}
	return true
}

func extractAuditContext(c *fiber.Ctx) (user.AdminAuditContext, bool) {
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return user.AdminAuditContext{}, false
	}
	return user.AdminAuditContext{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}, true
}

func mapServiceError(c *fiber.Ctx, err error, op string) error {
	var valErr *ValidationError
	switch {
	case errors.As(err, &valErr):
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: valErr.Message})
	case errors.Is(err, user.ErrInvalidRole), errors.Is(err, user.ErrInvalidStatus), errors.Is(err, user.ErrRolesRequired):
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	case errors.Is(err, user.ErrNotFound):
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: "user not found"})
	case errors.Is(err, user.ErrEmailTaken), errors.Is(err, user.ErrSelfModificationForbidden), errors.Is(err, user.ErrLastSuperAdminForbidden):
		return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: err.Error()})
	case errors.Is(err, context.DeadlineExceeded):
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
	default:
		log.Printf("[ERROR] Super admin operation (%s) failed: %v", op, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
	}
}

func requestContext(c *fiber.Ctx, timeout time.Duration) (context.Context, context.CancelFunc) {
	parent := c.UserContext()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}
