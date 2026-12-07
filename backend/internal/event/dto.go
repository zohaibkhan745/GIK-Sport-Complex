package event

import (
	"strconv"
	"time"
)

// PublicEventDTO represents the public view of a scheduled campus event (hides internal actor IDs).
type PublicEventDTO struct {
	ID           string  `json:"id"`
	FacilityID   string  `json:"facilityId"`
	FacilitySlug string  `json:"facilitySlug"`
	FacilityName string  `json:"facilityName"`
	Title        string  `json:"title"`
	Organizer    *string `json:"organizer,omitempty"`
	Description  *string `json:"description,omitempty"`
	StartTime    string  `json:"startTime"`
	EndTime      string  `json:"endTime"`
	Status       string  `json:"status"`
}

// EventDTO represents the full administrative view of a campus event.
type EventDTO struct {
	ID                 string  `json:"id"`
	FacilityID         string  `json:"facilityId"`
	FacilitySlug       string  `json:"facilitySlug"`
	FacilityName       string  `json:"facilityName"`
	Title              string  `json:"title"`
	Organizer          *string `json:"organizer,omitempty"`
	Description        *string `json:"description,omitempty"`
	StartTime          string  `json:"startTime"`
	EndTime            string  `json:"endTime"`
	Status             string  `json:"status"`
	CreatedBy          string  `json:"createdBy"`
	CancelledBy        *string `json:"cancelledBy,omitempty"`
	CancelledAt        *string `json:"cancelledAt,omitempty"`
	CancellationReason *string `json:"cancellationReason,omitempty"`
	CreatedAt          string  `json:"createdAt"`
	UpdatedAt          string  `json:"updatedAt"`
}

// CreateEventRequest defines the JSON payload for scheduling an event blockout.
type CreateEventRequest struct {
	FacilityID  string  `json:"facilityId"`
	Title       string  `json:"title"`
	Organizer   *string `json:"organizer,omitempty"`
	Description *string `json:"description,omitempty"`
	StartTime   string  `json:"startTime"`
	EndTime     string  `json:"endTime"`
}

// CancelEventRequest defines the optional payload for cancelling an event reservation.
type CancelEventRequest struct {
	Reason string `json:"reason"`
}

// ConflictingBookingDTO represents one overlapping confirmed booking in conflict previews.
type ConflictingBookingDTO struct {
	BookingID string `json:"bookingId"`
	SlotID    string `json:"slotId"`
	UserID    string `json:"userId"`
	UserEmail string `json:"userEmail"`
	UserName  string `json:"userName"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	FeePaisa  string `json:"feePaisa"`
}

// CancelledBookingDTO details an individual booking cancelled & refunded during event blockout creation.
type CancelledBookingDTO struct {
	BookingID           string `json:"bookingId"`
	SlotID              string `json:"slotId"`
	UserID              string `json:"userId"`
	FeePaisa            string `json:"feePaisa"`
	RefundTransactionID string `json:"refundTransactionId"`
}

// CreateEventResponse returns the created event and summary of atomically resolved slot/booking conflicts.
type CreateEventResponse struct {
	Event             EventDTO              `json:"event"`
	BlockedSlotCount  int                   `json:"blockedSlotCount"`
	CancelledBookings []CancelledBookingDTO `json:"cancelledBookings"`
	TotalRefundPaisa  string                `json:"totalRefundPaisa"`
}

// CancelEventResponse returns the cancelled event and count of unblocked slots.
type CancelEventResponse struct {
	Event              EventDTO `json:"event"`
	UnblockedSlotCount int64    `json:"unblockedSlotCount"`
}

// ErrorResponse represents a standardized JSON error payload.
type ErrorResponse struct {
	Error string `json:"error"`
}

// ToPublicEventDTO converts a domain Event to a sanitized public DTO.
func ToPublicEventDTO(e Event) PublicEventDTO {
	return PublicEventDTO{
		ID:           e.ID.String(),
		FacilityID:   e.FacilityID.String(),
		FacilitySlug: e.FacilitySlug,
		FacilityName: e.FacilityName,
		Title:        e.Title,
		Organizer:    e.Organizer,
		Description:  e.Description,
		StartTime:    e.StartTime.UTC().Format(time.RFC3339),
		EndTime:      e.EndTime.UTC().Format(time.RFC3339),
		Status:       string(e.Status),
	}
}

// ToPublicEventDTOs converts a slice of domain Events into a non-nil public DTO slice.
func ToPublicEventDTOs(events []Event) []PublicEventDTO {
	out := make([]PublicEventDTO, 0, len(events))
	for _, e := range events {
		out = append(out, ToPublicEventDTO(e))
	}
	return out
}

// ToEventDTO converts a domain Event to an administrative EventDTO.
func ToEventDTO(e Event) EventDTO {
	var cancelledBy *string
	if e.CancelledBy != nil {
		s := e.CancelledBy.String()
		cancelledBy = &s
	}
	var cancelledAt *string
	if e.CancelledAt != nil {
		s := e.CancelledAt.UTC().Format(time.RFC3339)
		cancelledAt = &s
	}

	return EventDTO{
		ID:                 e.ID.String(),
		FacilityID:         e.FacilityID.String(),
		FacilitySlug:       e.FacilitySlug,
		FacilityName:       e.FacilityName,
		Title:              e.Title,
		Organizer:          e.Organizer,
		Description:        e.Description,
		StartTime:          e.StartTime.UTC().Format(time.RFC3339),
		EndTime:            e.EndTime.UTC().Format(time.RFC3339),
		Status:             string(e.Status),
		CreatedBy:          e.CreatedBy.String(),
		CancelledBy:        cancelledBy,
		CancelledAt:        cancelledAt,
		CancellationReason: e.CancellationReason,
		CreatedAt:          e.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          e.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// ToEventDTOs converts a slice of domain Events into a non-nil administrative DTO slice.
func ToEventDTOs(events []Event) []EventDTO {
	out := make([]EventDTO, 0, len(events))
	for _, e := range events {
		out = append(out, ToEventDTO(e))
	}
	return out
}

// ToCreateEventResponse maps a CreateEventResult into its HTTP response DTO.
func ToCreateEventResponse(res CreateEventResult) CreateEventResponse {
	cancelled := make([]CancelledBookingDTO, 0, len(res.CancelledBookings))
	for _, c := range res.CancelledBookings {
		cancelled = append(cancelled, CancelledBookingDTO{
			BookingID:           c.BookingID.String(),
			SlotID:              c.SlotID.String(),
			UserID:              c.UserID.String(),
			FeePaisa:            strconv.FormatInt(c.FeePaisa, 10),
			RefundTransactionID: c.RefundTransactionID.String(),
		})
	}
	return CreateEventResponse{
		Event:             ToEventDTO(*res.Event),
		BlockedSlotCount:  res.BlockedSlotCount,
		CancelledBookings: cancelled,
		TotalRefundPaisa:  strconv.FormatInt(res.TotalRefundPaisa, 10),
	}
}
