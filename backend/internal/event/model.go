package event

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// EventStatus represents the lifecycle state of a campus event reservation.
type EventStatus string

const (
	EventStatusScheduled EventStatus = "SCHEDULED"
	EventStatusCancelled EventStatus = "CANCELLED"
)

// IsValidEventStatus reports whether s is a supported EventStatus.
func IsValidEventStatus(s string) bool {
	switch EventStatus(strings.ToUpper(strings.TrimSpace(s))) {
	case EventStatusScheduled, EventStatusCancelled:
		return true
	default:
		return false
	}
}

const (
	MaxTitleRunes       = 255
	MaxOrganizerRunes   = 255
	MaxDescriptionRunes = 4000
)

var (
	ErrInvalidInput          = errors.New("invalid event input")
	ErrFacilityNotFound      = errors.New("facility not found")
	ErrEventNotFound         = errors.New("event not found")
	ErrEventOverlap          = errors.New("facility already has a scheduled event overlapping this time window")
	ErrCheckedInBookingClash = errors.New("cannot block out window: one or more overlapping bookings have already checked in")
	ErrEventAlreadyCancelled = errors.New("event is already cancelled")
)

// ValidationError describes a domain validation failure safe to surface to clients.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidInput
}

// Event represents a facility reservation blockout for a campus athletic event (FR-08).
type Event struct {
	ID                 uuid.UUID   `json:"id"`
	FacilityID         uuid.UUID   `json:"facilityId"`
	FacilitySlug       string      `json:"facilitySlug"`
	FacilityName       string      `json:"facilityName"`
	Title              string      `json:"title"`
	Organizer          *string     `json:"organizer,omitempty"`
	Description        *string     `json:"description,omitempty"`
	StartTime          time.Time   `json:"startTime"`
	EndTime            time.Time   `json:"endTime"`
	Status             EventStatus `json:"status"`
	CreatedBy          uuid.UUID   `json:"createdBy"`
	CancelledBy        *uuid.UUID  `json:"cancelledBy,omitempty"`
	CancelledAt        *time.Time  `json:"cancelledAt,omitempty"`
	CancellationReason *string     `json:"cancellationReason,omitempty"`
	CreatedAt          time.Time   `json:"createdAt"`
	UpdatedAt          time.Time   `json:"updatedAt"`
}

// CreateEventInput defines validated parameters for scheduling a facility event blockout.
type CreateEventInput struct {
	FacilityID  uuid.UUID
	Title       string
	Organizer   *string
	Description *string
	StartTime   time.Time
	EndTime     time.Time
}

// Validate normalizes optional text fields and enforces structural invariants.
func (in *CreateEventInput) Validate() error {
	if in.FacilityID == uuid.Nil {
		return &ValidationError{Message: "facilityId is required"}
	}

	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return &ValidationError{Message: "title is required"}
	}
	if utf8.RuneCountInString(in.Title) > MaxTitleRunes {
		return &ValidationError{Message: fmt.Sprintf("title cannot exceed %d characters", MaxTitleRunes)}
	}

	if in.Organizer != nil {
		trimmed := strings.TrimSpace(*in.Organizer)
		if trimmed == "" {
			in.Organizer = nil
		} else {
			if utf8.RuneCountInString(trimmed) > MaxOrganizerRunes {
				return &ValidationError{Message: fmt.Sprintf("organizer cannot exceed %d characters", MaxOrganizerRunes)}
			}
			in.Organizer = &trimmed
		}
	}

	if in.Description != nil {
		trimmed := strings.TrimSpace(*in.Description)
		if trimmed == "" {
			in.Description = nil
		} else {
			if utf8.RuneCountInString(trimmed) > MaxDescriptionRunes {
				return &ValidationError{Message: fmt.Sprintf("description cannot exceed %d characters", MaxDescriptionRunes)}
			}
			in.Description = &trimmed
		}
	}

	if in.StartTime.IsZero() || in.EndTime.IsZero() {
		return &ValidationError{Message: "startTime and endTime are required"}
	}
	if !in.StartTime.Before(in.EndTime) {
		return &ValidationError{Message: "startTime must be strictly before endTime"}
	}

	return nil
}

// ConflictingBookingPreview describes an existing confirmed booking that overlaps a candidate event window.
type ConflictingBookingPreview struct {
	BookingID uuid.UUID
	SlotID    uuid.UUID
	UserID    uuid.UUID
	UserEmail string
	UserName  string
	StartTime time.Time
	EndTime   time.Time
	FeePaisa  int64
}

// CancelledBookingSummary records one booking automatically cancelled and refunded by an event blockout.
type CancelledBookingSummary struct {
	BookingID           uuid.UUID
	SlotID              uuid.UUID
	UserID              uuid.UUID
	FeePaisa            int64
	RefundTransactionID uuid.UUID
}

// CreateEventResult captures the scheduled event along with all atomic clash resolutions performed.
type CreateEventResult struct {
	Event             *Event
	BlockedSlotCount  int
	CancelledBookings []CancelledBookingSummary
	TotalRefundPaisa  int64
}

// AuditParams carries trusted actor context for FR-09 audit logging.
type AuditParams struct {
	ActorID   uuid.UUID
	IPAddress string
	UserAgent string
}
