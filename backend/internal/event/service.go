package event

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Clock abstracts time retrieval for deterministic testing.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now().UTC() }

// Service coordinates event reservations and conflict inspection.
type Service struct {
	repo  Repository
	clock Clock
}

// NewService constructs an event Service with real UTC clock.
func NewService(repo Repository) *Service {
	return &Service{repo: repo, clock: realClock{}}
}

// NewServiceWithClock constructs an event Service with a custom Clock for testing.
func NewServiceWithClock(repo Repository, clock Clock) *Service {
	if clock == nil {
		clock = realClock{}
	}
	return &Service{repo: repo, clock: clock}
}

// ListPublicEvents returns scheduled events matching optional filters.
func (s *Service) ListPublicEvents(ctx context.Context, facilityID *uuid.UUID, from, to *time.Time, limit, offset int) ([]Event, error) {
	if from != nil && to != nil && !from.Before(*to) {
		return nil, &ValidationError{Message: "from timestamp must be before to timestamp"}
	}
	return s.repo.ListPublicEvents(ctx, facilityID, from, to, limit, offset)
}

// ListAdminEvents returns all events matching optional facility and status filters.
func (s *Service) ListAdminEvents(ctx context.Context, facilityID *uuid.UUID, statusStr string, limit, offset int) ([]Event, error) {
	var statusPtr *EventStatus
	if trimmed := strings.TrimSpace(statusStr); trimmed != "" {
		upper := strings.ToUpper(trimmed)
		if !IsValidEventStatus(upper) {
			return nil, &ValidationError{Message: "invalid status filter: expected SCHEDULED or CANCELLED"}
		}
		st := EventStatus(upper)
		statusPtr = &st
	}
	return s.repo.ListAdminEvents(ctx, facilityID, statusPtr, limit, offset)
}

// PreviewConflicts returns overlapping confirmed/checked-in bookings for an event window without mutating state.
func (s *Service) PreviewConflicts(ctx context.Context, facilityID uuid.UUID, startTime, endTime time.Time) ([]ConflictingBookingPreview, error) {
	if facilityID == uuid.Nil {
		return nil, &ValidationError{Message: "facilityId is required"}
	}
	if startTime.IsZero() || endTime.IsZero() || !startTime.Before(endTime) {
		return nil, &ValidationError{Message: "startTime must be strictly before endTime"}
	}
	return s.repo.PreviewConflicts(ctx, facilityID, startTime, endTime)
}

// CreateEvent validates input and atomically creates the event blockout with clash cancellation & wallet refunds.
func (s *Service) CreateEvent(ctx context.Context, input CreateEventInput, audit AuditParams) (*CreateEventResult, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	return s.repo.CreateEventWithClashResolution(ctx, input, audit, s.clock.Now())
}

// CancelEvent cancels a scheduled event and unblocks affected slots atomically.
func (s *Service) CancelEvent(ctx context.Context, eventID uuid.UUID, audit AuditParams, reason string) (*Event, int64, error) {
	if eventID == uuid.Nil {
		return nil, 0, ErrEventNotFound
	}
	return s.repo.CancelEvent(ctx, eventID, audit, reason, s.clock.Now())
}
