package event

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
)

const maxEventPayloadBytes = 16 * 1024

// Manager defines the event service operations consumed by Handler.
type Manager interface {
	ListPublicEvents(ctx context.Context, facilityID *uuid.UUID, from, to *time.Time, limit, offset int) ([]Event, error)
	ListAdminEvents(ctx context.Context, facilityID *uuid.UUID, statusStr string, limit, offset int) ([]Event, error)
	PreviewConflicts(ctx context.Context, facilityID uuid.UUID, startTime, endTime time.Time) ([]ConflictingBookingPreview, error)
	CreateEvent(ctx context.Context, input CreateEventInput, audit AuditParams) (*CreateEventResult, error)
	CancelEvent(ctx context.Context, eventID uuid.UUID, audit AuditParams, reason string) (*Event, int64, error)
}

// Handler provides public and administrative HTTP endpoints for event management (FR-08).
type Handler struct {
	service      Manager
	queryTimeout time.Duration
}

// NewHandler constructs an event Handler with bounded query timeout.
func NewHandler(service Manager, queryTimeout time.Duration) *Handler {
	if queryTimeout <= 0 {
		queryTimeout = 5 * time.Second
	}
	return &Handler{
		service:      service,
		queryTimeout: queryTimeout,
	}
}

// RegisterPublicRoutes mounts read-only public event endpoints.
func (h *Handler) RegisterPublicRoutes(router fiber.Router) {
	router.Get("/events", h.ListPublic)
}

// RegisterAdminRoutes mounts director/super_admin event management endpoints.
func (h *Handler) RegisterAdminRoutes(
	router fiber.Router,
	requireOrigin fiber.Handler,
	requireAuth fiber.Handler,
	requireRole fiber.Handler,
) {
	router.Get("/admin/events", requireAuth, requireRole, h.ListAdmin)
	router.Get("/admin/events/conflicts", requireAuth, requireRole, h.PreviewConflicts)
	router.Post("/admin/events", requireOrigin, requireAuth, requireRole, h.Create)
	router.Post("/admin/events/:id/cancel", requireOrigin, requireAuth, requireRole, h.Cancel)
}

func requestContext(c *fiber.Ctx, timeout time.Duration) (context.Context, context.CancelFunc) {
	parent := c.UserContext()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}

func parsePage(c *fiber.Ctx) (int, int, error) {
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			return 0, 0, errors.New("limit must be an integer between 1 and 100")
		}
		limit = v
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer")
		}
		offset = v
	}
	return limit, offset, nil
}

func parseOptionalUUID(raw string, field string) (*uuid.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	id, err := uuid.Parse(trimmed)
	if err != nil || id == uuid.Nil {
		return nil, fmt.Errorf("invalid %s: must be a valid UUID", field)
	}
	return &id, nil
}

func parseOptionalTime(raw string, field string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: expected RFC3339 timestamp", field)
	}
	utc := t.UTC()
	return &utc, nil
}

// ListPublic handles GET /api/events.
func (h *Handler) ListPublic(c *fiber.Ctx) error {
	facID, err := parseOptionalUUID(c.Query("facilityId"), "facilityId")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}
	fromT, err := parseOptionalTime(c.Query("from"), "from")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}
	toT, err := parseOptionalTime(c.Query("to"), "to")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}
	limit, offset, err := parsePage(c)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	events, err := h.service.ListPublicEvents(ctx, facID, fromT, toT, limit, offset)
	if err != nil {
		return h.mapError(c, err, "list public events")
	}
	return c.Status(fiber.StatusOK).JSON(ToPublicEventDTOs(events))
}

// ListAdmin handles GET /api/admin/events.
func (h *Handler) ListAdmin(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	facID, err := parseOptionalUUID(c.Query("facilityId"), "facilityId")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}
	limit, offset, err := parsePage(c)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	events, err := h.service.ListAdminEvents(ctx, facID, c.Query("status"), limit, offset)
	if err != nil {
		return h.mapError(c, err, "list admin events")
	}
	return c.Status(fiber.StatusOK).JSON(ToEventDTOs(events))
}

// PreviewConflicts handles GET /api/admin/events/conflicts?facilityId=...&startTime=...&endTime=...
func (h *Handler) PreviewConflicts(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	facID, err := parseOptionalUUID(c.Query("facilityId"), "facilityId")
	if err != nil || facID == nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "facilityId query parameter is required and must be a valid UUID"})
	}
	startT, err := parseOptionalTime(c.Query("startTime"), "startTime")
	if err != nil || startT == nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "startTime query parameter is required in RFC3339 format"})
	}
	endT, err := parseOptionalTime(c.Query("endTime"), "endTime")
	if err != nil || endT == nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "endTime query parameter is required in RFC3339 format"})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	previews, err := h.service.PreviewConflicts(ctx, *facID, *startT, *endT)
	if err != nil {
		return h.mapError(c, err, "preview event conflicts")
	}

	out := make([]ConflictingBookingDTO, 0, len(previews))
	for _, p := range previews {
		out = append(out, ConflictingBookingDTO{
			BookingID: p.BookingID.String(),
			SlotID:    p.SlotID.String(),
			UserID:    p.UserID.String(),
			UserEmail: p.UserEmail,
			UserName:  p.UserName,
			StartTime: p.StartTime.UTC().Format(time.RFC3339),
			EndTime:   p.EndTime.UTC().Format(time.RFC3339),
			FeePaisa:  strconv.FormatInt(p.FeePaisa, 10),
		})
	}
	return c.Status(fiber.StatusOK).JSON(out)
}

// Create handles POST /api/admin/events.
// Atomically blocks the facility window, cancels & 100%-refunds conflicting Padel bookings, and logs FR-09 audit.
func (h *Handler) Create(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	mediaType, _, _ := mime.ParseMediaType(c.Get("Content-Type"))
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	body := c.Body()
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "request body cannot be empty"})
	}
	if len(body) > maxEventPayloadBytes {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{Error: "request body too large"})
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req CreateEventRequest
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: fmt.Sprintf("malformed request payload: %v", err)})
	}
	if dec.More() {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "malformed request payload: unexpected extra tokens"})
	}

	facID, err := uuid.Parse(strings.TrimSpace(req.FacilityID))
	if err != nil || facID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid facilityId: must be a valid UUID"})
	}
	startT, err := time.Parse(time.RFC3339, strings.TrimSpace(req.StartTime))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid startTime: expected RFC3339 timestamp"})
	}
	endT, err := time.Parse(time.RFC3339, strings.TrimSpace(req.EndTime))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid endTime: expected RFC3339 timestamp"})
	}

	input := CreateEventInput{
		FacilityID:  facID,
		Title:       req.Title,
		Organizer:   req.Organizer,
		Description: req.Description,
		StartTime:   startT.UTC(),
		EndTime:     endT.UTC(),
	}
	if err := input.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}

	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	res, err := h.service.CreateEvent(ctx, input, audit)
	if err != nil {
		return h.mapError(c, err, "create event")
	}

	return c.Status(fiber.StatusCreated).JSON(ToCreateEventResponse(*res))
}

// Cancel handles POST /api/admin/events/:id/cancel.
func (h *Handler) Cancel(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	eventID, err := uuid.Parse(strings.TrimSpace(c.Params("id")))
	if err != nil || eventID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid event ID: must be a valid UUID"})
	}

	var req CancelEventRequest
	if len(bytes.TrimSpace(c.Body())) > 0 {
		mediaType, _, _ := mime.ParseMediaType(c.Get("Content-Type"))
		if mediaType != "application/json" {
			return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
				Error: "unsupported media type: Content-Type must be application/json",
			})
		}
		if len(c.Body()) > maxEventPayloadBytes {
			return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{Error: "request body too large"})
		}
		dec := json.NewDecoder(bytes.NewReader(c.Body()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: fmt.Sprintf("malformed request payload: %v", err)})
		}
		if dec.More() {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "malformed request payload: unexpected extra tokens"})
		}
	}

	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	ev, unblocked, err := h.service.CancelEvent(ctx, eventID, audit, req.Reason)
	if err != nil {
		return h.mapError(c, err, "cancel event")
	}

	return c.Status(fiber.StatusOK).JSON(CancelEventResponse{
		Event:              ToEventDTO(*ev),
		UnblockedSlotCount: unblocked,
	})
}

func (h *Handler) mapError(c *fiber.Ctx, err error, op string) error {
	var valErr *ValidationError
	switch {
	case errors.As(err, &valErr), errors.Is(err, ErrInvalidInput):
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	case errors.Is(err, ErrFacilityNotFound):
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: ErrFacilityNotFound.Error()})
	case errors.Is(err, ErrEventNotFound):
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: ErrEventNotFound.Error()})
	case errors.Is(err, ErrEventOverlap):
		return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: ErrEventOverlap.Error()})
	case errors.Is(err, ErrCheckedInBookingClash):
		return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: ErrCheckedInBookingClash.Error()})
	case errors.Is(err, ErrEventAlreadyCancelled):
		return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: ErrEventAlreadyCancelled.Error()})
	case errors.Is(err, context.DeadlineExceeded):
		log.Printf("[WARN] Event %s timed out after %s: %v", op, h.queryTimeout, err)
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
	default:
		log.Printf("[ERROR] Event %s failed: %v", op, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
	}
}
