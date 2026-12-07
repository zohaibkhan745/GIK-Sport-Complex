package event

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/user"
)

type fakeEventRepo struct {
	publicEvents []Event
	adminEvents  []Event
	conflicts    []ConflictingBookingPreview
	createRes    *CreateEventResult
	createErr    error
	cancelEv     *Event
	cancelCount  int64
	cancelErr    error
	listErr      error
	capturedAudit AuditParams
}

func (f *fakeEventRepo) ListPublicEvents(ctx context.Context, facilityID *uuid.UUID, from, to *time.Time, limit, offset int) ([]Event, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.publicEvents == nil {
		return make([]Event, 0), nil
	}
	return f.publicEvents, nil
}

func (f *fakeEventRepo) ListAdminEvents(ctx context.Context, facilityID *uuid.UUID, status *EventStatus, limit, offset int) ([]Event, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.adminEvents == nil {
		return make([]Event, 0), nil
	}
	return f.adminEvents, nil
}

func (f *fakeEventRepo) PreviewConflicts(ctx context.Context, facilityID uuid.UUID, startTime, endTime time.Time) ([]ConflictingBookingPreview, error) {
	if f.conflicts == nil {
		return make([]ConflictingBookingPreview, 0), nil
	}
	return f.conflicts, nil
}

func (f *fakeEventRepo) CreateEventWithClashResolution(ctx context.Context, input CreateEventInput, audit AuditParams, now time.Time) (*CreateEventResult, error) {
	f.capturedAudit = audit
	if f.createErr != nil {
		return nil, f.createErr
	}
	return f.createRes, nil
}

func (f *fakeEventRepo) CancelEvent(ctx context.Context, eventID uuid.UUID, audit AuditParams, reason string, now time.Time) (*Event, int64, error) {
	f.capturedAudit = audit
	if f.cancelErr != nil {
		return nil, 0, f.cancelErr
	}
	return f.cancelEv, f.cancelCount, nil
}

func setupEventTestApp(repo Repository, principalUser *user.User) *fiber.App {
	app := fiber.New()
	api := app.Group("/api")
	svc := NewService(repo)
	h := NewHandler(svc, 2*time.Second)

	h.RegisterPublicRoutes(api)
	allowAll := func(c *fiber.Ctx) error { return c.Next() }
	injectAuth := func(c *fiber.Ctx) error {
		if principalUser == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized"})
		}
		authentication.SetPrincipalForTest(c, &authentication.AuthenticatedPrincipal{User: principalUser})
		return c.Next()
	}
	h.RegisterAdminRoutes(api, allowAll, injectAuth, allowAll)
	return app
}

func TestHandler_Events(t *testing.T) {
	director := &user.User{
		ID:    uuid.New(),
		Roles: []user.Role{user.RoleSportsDirector},
	}
	facID := uuid.New()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

	t.Run("GET /api/events returns empty non-nil JSON array", func(t *testing.T) {
		app := setupEventTestApp(&fakeEventRepo{}, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if strings.TrimSpace(string(body)) != "[]" {
			t.Errorf("expected [], got %s", string(body))
		}
	})

	t.Run("POST /api/admin/events creates event and returns 201 with clash summary", func(t *testing.T) {
		evID := uuid.New()
		repo := &fakeEventRepo{
			createRes: &CreateEventResult{
				Event: &Event{
					ID:           evID,
					FacilityID:   facID,
					FacilitySlug: "glass-padel-courts",
					FacilityName: "Padel Court",
					Title:        "Intervarsity Padel",
					StartTime:    now,
					EndTime:      now.Add(2 * time.Hour),
					Status:       EventStatusScheduled,
					CreatedBy:    director.ID,
					CreatedAt:    now,
					UpdatedAt:    now,
				},
				BlockedSlotCount: 2,
				CancelledBookings: []CancelledBookingSummary{
					{
						BookingID:           uuid.New(),
						SlotID:              uuid.New(),
						UserID:              uuid.New(),
						FeePaisa:            100000,
						RefundTransactionID: uuid.New(),
					},
				},
				TotalRefundPaisa: 100000,
			},
		}
		app := setupEventTestApp(repo, director)

		payload := `{"facilityId":"` + facID.String() + `","title":"Intervarsity Padel","startTime":"2026-12-10T10:00:00Z","endTime":"2026-12-10T12:00:00Z"}`
		req := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 201 Created, got %d: %s", resp.StatusCode, string(b))
		}
		if repo.capturedAudit.ActorID != director.ID {
			t.Errorf("expected actor ID %s, got %s", director.ID, repo.capturedAudit.ActorID)
		}

		var out CreateEventResponse
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if out.BlockedSlotCount != 2 || len(out.CancelledBookings) != 1 || out.TotalRefundPaisa != "100000" {
			t.Errorf("unexpected response DTO: %+v", out)
		}
	})

	t.Run("POST /api/admin/events rejects unknown fields, overlap 409, and sanitized 500", func(t *testing.T) {
		repo := &fakeEventRepo{createErr: ErrEventOverlap}
		app := setupEventTestApp(repo, director)

		// Unknown field -> 400
		reqUnknown := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewBufferString(`{"facilityId":"`+facID.String()+`","title":"X","startTime":"2026-12-10T10:00:00Z","endTime":"2026-12-10T12:00:00Z","actorId":"spoof"}`))
		reqUnknown.Header.Set("Content-Type", "application/json")
		respUnknown, _ := app.Test(reqUnknown)
		_ = respUnknown.Body.Close()
		if respUnknown.StatusCode != http.StatusBadRequest {
			t.Errorf("expected 400 on unknown field, got %d", respUnknown.StatusCode)
		}

		// Overlap -> 409
		reqOverlap := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewBufferString(`{"facilityId":"`+facID.String()+`","title":"X","startTime":"2026-12-10T10:00:00Z","endTime":"2026-12-10T12:00:00Z"}`))
		reqOverlap.Header.Set("Content-Type", "application/json")
		respOverlap, _ := app.Test(reqOverlap)
		_ = respOverlap.Body.Close()
		if respOverlap.StatusCode != http.StatusConflict {
			t.Errorf("expected 409 on event overlap, got %d", respOverlap.StatusCode)
		}

		// Internal error -> sanitized 500
		repo.createErr = errors.New("pgx internal leak")
		reqErr := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewBufferString(`{"facilityId":"`+facID.String()+`","title":"X","startTime":"2026-12-10T10:00:00Z","endTime":"2026-12-10T12:00:00Z"}`))
		reqErr.Header.Set("Content-Type", "application/json")
		respErr, _ := app.Test(reqErr)
		bodyErr, _ := io.ReadAll(respErr.Body)
		_ = respErr.Body.Close()
		if respErr.StatusCode != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", respErr.StatusCode)
		}
		if strings.Contains(string(bodyErr), "pgx internal leak") {
			t.Errorf("internal error leaked in response: %s", string(bodyErr))
		}
	})
}
