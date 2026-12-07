package facility

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
)

// Reader defines the read-only persistence operations required by facility HTTP handlers.
type Reader interface {
	List(ctx context.Context) ([]Facility, error)
	GetBySlug(ctx context.Context, slug string) (*Facility, error)
}

// UpdateScheduleRequest defines the expected JSON payload for updating a recurring schedule window.
type UpdateScheduleRequest struct {
	DayOfWeek int    `json:"dayOfWeek"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Audience  string `json:"audience"`
}

// CreateScheduleRequest defines the expected JSON payload for creating a recurring schedule window.
type CreateScheduleRequest struct {
	DayOfWeek int    `json:"dayOfWeek"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Audience  string `json:"audience"`
}

// CreateFacilityRequest defines the expected JSON payload for creating a new facility.
type CreateFacilityRequest struct {
	Name        string  `json:"name"`
	Slug        *string `json:"slug,omitempty"`
	Description *string `json:"description,omitempty"`
	Location    *string `json:"location,omitempty"`
	Status      *string `json:"status,omitempty"`
	StatusUntil *string `json:"statusUntil,omitempty"`
	StatusNote  *string `json:"statusNote,omitempty"`
	ReservedFor *string `json:"reservedFor,omitempty"`
}

// UpdateFacilityRequest defines the payload for updating facility attributes.
type UpdateFacilityRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Location    *string `json:"location,omitempty"`
	Status      *string `json:"status,omitempty"`
	StatusUntil *string `json:"statusUntil,omitempty"`
	StatusNote  *string `json:"statusNote,omitempty"`
	ReservedFor *string `json:"reservedFor,omitempty"`
}

// Handler provides HTTP handlers for facility read and write endpoints.
type Handler struct {
	repo         Repository
	scheduleSvc  *ScheduleService
	queryTimeout time.Duration
}

// NewHandler constructs a Handler with the specified repository and query timeout.
func NewHandler(repo Repository, queryTimeout time.Duration) *Handler {
	if queryTimeout <= 0 {
		queryTimeout = 5 * time.Second
	}
	return &Handler{
		repo:         repo,
		scheduleSvc:  DefaultScheduleService(),
		queryTimeout: queryTimeout,
	}
}

// RegisterRoutes mounts public facility read endpoints on the specified Fiber router.
func (h *Handler) RegisterRoutes(router fiber.Router) {
	router.Get("/facilities", h.List)
	router.Get("/facilities/:slug", h.GetBySlug)
}

// RegisterEligibilityRoute mounts the authenticated GET /facilities/:slug/eligibility endpoint.
func (h *Handler) RegisterEligibilityRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.CheckEligibility)
	router.Get("/facilities/:slug/eligibility", handlers...)
}

// RegisterScheduleUpdateRoute mounts the protected PUT /facilities/:slug/schedules/:id endpoint
// preceded by the supplied middleware chain.
func (h *Handler) RegisterScheduleUpdateRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.UpdateSchedule)
	router.Put("/facilities/:slug/schedules/:id", handlers...)
}

// RegisterScheduleDeleteRoute mounts the protected DELETE /facilities/:slug/schedules/:id endpoint
// preceded by the supplied middleware chain.
func (h *Handler) RegisterScheduleDeleteRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.DeleteSchedule)
	router.Delete("/facilities/:slug/schedules/:id", handlers...)
}

// RegisterScheduleCreateRoute mounts the protected POST /facilities/:slug/schedules endpoint
// preceded by the supplied middleware chain.
func (h *Handler) RegisterScheduleCreateRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.CreateSchedule)
	router.Post("/facilities/:slug/schedules", handlers...)
}

// RegisterFacilityCreateRoute mounts the protected POST /facilities endpoint
// preceded by the supplied middleware chain.
func (h *Handler) RegisterFacilityCreateRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.CreateFacility)
	router.Post("/facilities", handlers...)
}

// RegisterFacilityUpdateRoute mounts the protected PATCH /facilities/:slug endpoint
// preceded by the supplied middleware chain.
func (h *Handler) RegisterFacilityUpdateRoute(router fiber.Router, middleware ...fiber.Handler) {
	handlers := make([]fiber.Handler, 0, len(middleware)+1)
	handlers = append(handlers, middleware...)
	handlers = append(handlers, h.UpdateFacility)
	router.Patch("/facilities/:slug", handlers...)
}

// List handles GET /api/facilities.
func (h *Handler) List(c *fiber.Ctx) error {
	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	facilities, err := h.repo.List(ctx)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Facility list query timed out after %s: %v", h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}
		log.Printf("[ERROR] Facility list failed: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusOK).JSON(ToFacilityResponses(facilities))
}

// GetBySlug handles GET /api/facilities/:slug.
func (h *Handler) GetBySlug(c *fiber.Ctx) error {
	slug := c.Params("slug")
	if slug == "" {
		slug = c.Params("id")
	}
	if slug == "" {
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
			Error: "facility not found",
		})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	fac, err := h.repo.GetBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
				Error: "facility not found",
			})
		}
		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Facility detail query for %q timed out after %s: %v", slug, h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}
		log.Printf("[ERROR] Facility detail query for %q failed: %v", slug, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusOK).JSON(ToFacilityResponse(*fac))
}

// CheckEligibility handles GET /api/facilities/:slug/eligibility for authenticated users.
func (h *Handler) CheckEligibility(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	slug := strings.TrimSpace(c.Params("slug"))
	if slug == "" {
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: "facility not found"})
	}

	evalTS, err := parsePKTEvaluationTime(c.Query("dayOfWeek"), c.Query("time"), time.Now())
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	fac, err := h.repo.GetBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: "facility not found"})
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
		}
		log.Printf("[ERROR] Eligibility lookup for %q failed: %v", slug, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
	}

	svc := h.scheduleSvc
	if svc == nil {
		svc = DefaultScheduleService()
	}
	decision := svc.EvaluateFacilityAccessAt(principal.User, fac, evalTS)

	windowsDTO := make([]ScheduleResponse, 0, len(decision.MatchingWindows))
	for _, s := range decision.MatchingWindows {
		windowsDTO = append(windowsDTO, ToScheduleResponse(s))
	}

	return c.Status(fiber.StatusOK).JSON(EligibilityResponse{
		FacilitySlug:    fac.Slug,
		FacilityStatus:  string(decision.FacilityStatus),
		Allowed:         decision.Allowed,
		MatchedPolicy:   decision.MatchedPolicy,
		MatchedAudience: decision.MatchedAudience,
		Reason:          decision.Reason,
		EvaluatedAtPKT:  evalTS.In(pktLocation).Format(time.RFC3339),
		MatchingWindows: windowsDTO,
	})
}

func parsePKTEvaluationTime(dayParam, timeParam string, now time.Time) (time.Time, error) {
	pktNow := now.In(pktLocation)
	if strings.TrimSpace(dayParam) == "" && strings.TrimSpace(timeParam) == "" {
		return pktNow, nil
	}

	targetDay := isoWeekday(pktNow.Weekday())
	if strings.TrimSpace(dayParam) != "" {
		d, err := strconv.Atoi(strings.TrimSpace(dayParam))
		if err != nil || d < 1 || d > 7 {
			return time.Time{}, errors.New("dayOfWeek must be an integer between 1 and 7")
		}
		targetDay = d
	}

	wallSec := pktNow.Hour()*3600 + pktNow.Minute()*60 + pktNow.Second()
	if strings.TrimSpace(timeParam) != "" {
		parsed, err := ParseWallClockSeconds(strings.TrimSpace(timeParam), false)
		if err != nil {
			return time.Time{}, fmt.Errorf("time %w", err)
		}
		wallSec = parsed
	}

	// Anchor onto a canonical Monday-start week (2026-04-06 is Monday) in PKT.
	baseMonday := time.Date(2026, 4, 6, 0, 0, 0, 0, pktLocation)
	return baseMonday.AddDate(0, 0, targetDay-1).Add(time.Duration(wallSec) * time.Second), nil
}

// CreateFacility handles POST /api/facilities.
// It requires an authenticated principal holding sports_director or super_admin role,
// validates the request payload, and creates a new facility with an audit trail in a single transaction.
func (h *Handler) CreateFacility(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	// 1. Content-Type Check: Require application/json
	ct := c.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	// 2. Body Size Bound
	body := c.Body()
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "request body cannot be empty",
		})
	}
	if len(body) > 8192 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{
			Error: "request body too large",
		})
	}

	// 3. JSON Parsing with DisallowUnknownFields
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req CreateFacilityRequest
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: fmt.Sprintf("malformed request payload: %v", err),
		})
	}
	if dec.More() {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "malformed request payload: unexpected extra tokens after JSON object",
		})
	}

	// 4. Map to domain input
	var slug string
	if req.Slug != nil {
		slug = *req.Slug
	}
	var status OperationalStatus
	if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
		status = OperationalStatus(strings.TrimSpace(*req.Status))
	} else {
		status = StatusActive
	}

	var statusUntil *time.Time
	if req.StatusUntil != nil && strings.TrimSpace(*req.StatusUntil) != "" {
		raw := strings.TrimSpace(*req.StatusUntil)
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			parsed, err = time.Parse("2006-01-02T15:04", raw)
			if err != nil {
				parsed, err = time.Parse("2006-01-02T15:04:05", raw)
				if err != nil {
					return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
						Error: fmt.Sprintf("invalid statusUntil timestamp: %v (expected ISO-8601 format)", err),
					})
				}
			}
		}
		statusUntil = &parsed
	}

	input := CreateFacilityInput{
		Name:        req.Name,
		Slug:        slug,
		Description: req.Description,
		Status:      status,
		StatusUntil: statusUntil,
		StatusNote:  req.StatusNote,
		ReservedFor: req.ReservedFor,
	}

	if err := input.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: err.Error(),
		})
	}

	// 5. Extract Actor ID from authenticated principal
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}

	// 6. Execute audited creation under bounded context deadline
	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	created, err := h.repo.CreateFacilityWithAudit(ctx, input, audit)
	if err != nil {
		var valErr *FacilityValidationError
		if errors.As(err, &valErr) || errors.Is(err, ErrFacilityValidation) || errors.Is(err, ErrInvalidInput) {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
				Error: err.Error(),
			})
		}

		var dupErr *DuplicateFacilityError
		if errors.As(err, &dupErr) || errors.Is(err, ErrDuplicateFacility) {
			return c.Status(fiber.StatusConflict).JSON(ErrorResponse{
				Error: dupErr.Error(),
			})
		}

		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Facility creation timed out after %s: %v", h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}

		log.Printf("[ERROR] Facility creation failed: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(ToFacilityResponse(*created))
}

// UpdateFacility handles PATCH /api/facilities/:slug.
// It requires an authenticated principal holding sports_director or super_admin role,
// validates the request payload, and executes the audited facility update in a single transaction.
func (h *Handler) UpdateFacility(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	// 1. Validate facility slug
	rawSlug := c.Params("slug")
	slug, err := url.PathUnescape(rawSlug)
	if err != nil {
		slug = rawSlug
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
			Error: "facility not found",
		})
	}

	// 2. Content-Type Check: Require application/json
	ct := c.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	// 3. Body Size Bound
	body := c.Body()
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "request body cannot be empty",
		})
	}
	if len(body) > 8192 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{
			Error: "request body too large",
		})
	}

	// 4. JSON Parsing
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req UpdateFacilityRequest
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: fmt.Sprintf("malformed request payload: %v", err),
		})
	}
	if dec.More() {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "malformed request payload: unexpected extra tokens after JSON object",
		})
	}

	// 5. Build domain input
	var opStatus *OperationalStatus
	if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
		st := OperationalStatus(strings.TrimSpace(*req.Status))
		opStatus = &st
	}

	var statusUntil *time.Time
	var clearStatusUntil bool
	if req.StatusUntil != nil {
		raw := strings.TrimSpace(*req.StatusUntil)
		if raw == "" {
			clearStatusUntil = true
		} else {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				parsed, err = time.Parse("2006-01-02T15:04", raw)
				if err != nil {
					parsed, err = time.Parse("2006-01-02T15:04:05", raw)
					if err != nil {
						return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
							Error: fmt.Sprintf("invalid statusUntil timestamp: %v (expected ISO-8601 format)", err),
						})
					}
				}
			}
			statusUntil = &parsed
		}
	}

	var statusNote *string
	var clearStatusNote bool
	if req.StatusNote != nil {
		trimmed := strings.TrimSpace(*req.StatusNote)
		if trimmed == "" {
			clearStatusNote = true
		} else {
			statusNote = &trimmed
		}
	}

	var reservedFor *string
	var clearReservedFor bool
	if req.ReservedFor != nil {
		trimmed := strings.TrimSpace(*req.ReservedFor)
		if trimmed == "" {
			clearReservedFor = true
		} else {
			reservedFor = &trimmed
		}
	}

	// If status is being set to active, clear any previous statusUntil and reservedFor unless explicitly specified
	if opStatus != nil && *opStatus == StatusActive {
		clearStatusUntil = true
		clearReservedFor = true
	}

	input := UpdateFacilityInput{
		Name:             req.Name,
		Description:      req.Description,
		Status:           opStatus,
		StatusUntil:      statusUntil,
		ClearStatusUntil: clearStatusUntil,
		StatusNote:       statusNote,
		ClearStatusNote:  clearStatusNote,
		ReservedFor:      reservedFor,
		ClearReservedFor: clearReservedFor,
	}

	if err := input.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: err.Error(),
		})
	}

	// 6. Extract actor from authenticated principal
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	fac, err := h.repo.UpdateFacilityWithAudit(ctx, slug, input, audit)
	if err != nil {
		var notFoundErr *NotFoundError
		if errors.As(err, &notFoundErr) || errors.Is(err, ErrNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
				Error: "facility not found",
			})
		}
		var valErr *FacilityValidationError
		if errors.As(err, &valErr) || errors.Is(err, ErrFacilityValidation) || errors.Is(err, ErrInvalidInput) {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
				Error: err.Error(),
			})
		}
		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Facility update for %q timed out after %s: %v", slug, h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}
		log.Printf("[ERROR] Facility update for %q failed: %v", slug, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusOK).JSON(ToFacilityResponse(*fac))
}

// UpdateSchedule handles PUT /api/facilities/:slug/schedules/:id.
// It requires an authenticated principal holding sports_director or super_admin role,
// validates the request payload, and executes an audited timetable update in a single transaction.
func (h *Handler) UpdateSchedule(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	// 1. Validate facility slug
	rawSlug := c.Params("slug")
	slug, err := url.PathUnescape(rawSlug)
	if err != nil {
		slug = rawSlug
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
			Error: "facility not found",
		})
	}

	// 2. Validate schedule UUID
	scheduleIDParam := c.Params("id")
	scheduleID, err := uuid.Parse(scheduleIDParam)
	if err != nil || scheduleID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "invalid schedule id: must be a valid non-nil UUID",
		})
	}

	// 3. Content-Type Check: Require application/json
	ct := c.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	// 4. Body Size Bound: Reject empty or payloads larger than 4KB
	body := c.Body()
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "request body cannot be empty",
		})
	}
	if len(body) > 4096 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{
			Error: "request body too large",
		})
	}

	// 5. JSON Parsing with DisallowUnknownFields to reject unexpected fields
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req UpdateScheduleRequest
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: fmt.Sprintf("malformed request payload: %v", err),
		})
	}
	if dec.More() {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "malformed request payload: unexpected extra tokens after JSON object",
		})
	}

	// 6. Map to domain input and validate contract rules
	input := UpdateScheduleInput{
		DayOfWeek: req.DayOfWeek,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
		Audience:  req.Audience,
	}
	if err := input.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: err.Error(),
		})
	}

	// 7. Extract Actor ID from authenticated principal (never from headers or body)
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	// Optional IP and user-agent left unset for this chunk per specification
	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: "",
		UserAgent: "",
	}

	// 8. Execute audited update under bounded context deadline
	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	saved, err := h.repo.UpdateScheduleWithAudit(ctx, slug, scheduleID, input, audit)
	if err != nil {
		var valErr *ScheduleValidationError
		if errors.As(err, &valErr) || errors.Is(err, ErrInvalidInput) {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
				Error: err.Error(),
			})
		}

		var notFoundErr *ScheduleNotFoundError
		if errors.As(err, &notFoundErr) || errors.Is(err, ErrScheduleNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
				Error: "schedule not found for facility",
			})
		}

		var dupErr *DuplicateScheduleError
		if errors.As(err, &dupErr) || errors.Is(err, ErrDuplicateSchedule) {
			return c.Status(fiber.StatusConflict).JSON(ErrorResponse{
				Error: "schedule window duplicates an existing window for this facility",
			})
		}

		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Schedule update for facility %q schedule %s timed out after %s: %v", slug, scheduleID, h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}

		log.Printf("[ERROR] Schedule update failed for facility %q schedule %s: %v", slug, scheduleID, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusOK).JSON(ToScheduleResponse(*saved))
}

// DeleteSchedule handles DELETE /api/facilities/:slug/schedules/:id.
// It requires an authenticated principal holding sports_director or super_admin role,
// validates the facility slug and schedule UUID parameters, and executes an audited deletion.
// Returns HTTP 204 No Content with an empty body on successful commit.
func (h *Handler) DeleteSchedule(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	// 1. Validate facility slug
	slug := strings.TrimSpace(c.Params("slug"))
	if slug == "" {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "facility slug cannot be blank",
		})
	}

	// 2. Validate schedule UUID
	scheduleIDParam := c.Params("id")
	scheduleID, err := uuid.Parse(scheduleIDParam)
	if err != nil || scheduleID == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "invalid schedule id: must be a valid non-nil UUID",
		})
	}

	// 3. Extract Actor ID from authenticated principal (never trust client headers or body)
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: "",
		UserAgent: "",
	}

	// 4. Execute audited deletion under bounded context deadline
	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	err = h.repo.DeleteScheduleWithAudit(ctx, slug, scheduleID, audit)
	if err != nil {
		var notFoundErr *ScheduleNotFoundError
		if errors.As(err, &notFoundErr) || errors.Is(err, ErrScheduleNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
				Error: "schedule not found for facility",
			})
		}

		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Schedule deletion for facility %q schedule %s timed out after %s: %v", slug, scheduleID, h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}

		log.Printf("[ERROR] Schedule deletion failed for facility %q schedule %s: %v", slug, scheduleID, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.SendStatus(fiber.StatusNoContent)
}

// CreateSchedule handles POST /api/facilities/:slug/schedules.
// It requires an authenticated principal holding sports_director or super_admin role,
// validates the facility slug and request body, and executes an audited window creation.
// Returns HTTP 201 Created with the created ScheduleResponse shape on successful commit.
func (h *Handler) CreateSchedule(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	// 1. Validate facility slug
	rawSlug := c.Params("slug")
	slug, err := url.PathUnescape(rawSlug)
	if err != nil {
		slug = rawSlug
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
			Error: "facility not found",
		})
	}

	// 2. Content-Type Check: Require application/json
	ct := c.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	// 3. Body Size Bound: Reject empty or payloads larger than 4KB
	body := c.Body()
	if len(body) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "request body cannot be empty",
		})
	}
	if len(body) > 4096 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{
			Error: "request body too large",
		})
	}

	// 4. JSON Parsing with DisallowUnknownFields to reject unexpected fields
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req CreateScheduleRequest
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: fmt.Sprintf("malformed request payload: %v", err),
		})
	}
	if dec.More() {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "malformed request payload: unexpected extra tokens after JSON object",
		})
	}

	// 5. Map to domain input and validate contract rules
	input := CreateScheduleInput{
		DayOfWeek: req.DayOfWeek,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
		Audience:  req.Audience,
	}

	if err := input.Validate(); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: err.Error(),
		})
	}

	// 6. Extract Actor ID from authenticated principal (never trust client headers or body)
	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "unauthorized: authentication required",
		})
	}

	audit := AuditParams{
		ActorID:   principal.User.ID,
		IPAddress: c.IP(),
		UserAgent: c.Get("User-Agent"),
	}

	// 7. Execute audited creation under bounded context deadline
	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	saved, err := h.repo.CreateScheduleWithAudit(ctx, slug, input, audit)
	if err != nil {
		var notFoundErr *NotFoundError
		if errors.As(err, &notFoundErr) || errors.Is(err, ErrNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
				Error: "facility not found",
			})
		}

		var valErr *ScheduleValidationError
		if errors.As(err, &valErr) || errors.Is(err, ErrInvalidInput) {
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
				Error: err.Error(),
			})
		}

		var dupErr *DuplicateScheduleError
		if errors.As(err, &dupErr) || errors.Is(err, ErrDuplicateSchedule) {
			return c.Status(fiber.StatusConflict).JSON(ErrorResponse{
				Error: "schedule window duplicates an existing window for this facility",
			})
		}

		if errors.Is(err, context.DeadlineExceeded) {
			log.Printf("[WARN] Schedule creation for facility %q timed out after %s: %v", slug, h.queryTimeout, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		}

		log.Printf("[ERROR] Schedule creation failed for facility %q: %v", slug, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
			Error: "internal server error",
		})
	}

	return c.Status(fiber.StatusCreated).JSON(ToScheduleResponse(*saved))
}

func requestContext(c *fiber.Ctx, timeout time.Duration) (context.Context, context.CancelFunc) {
	parent := c.UserContext()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}
