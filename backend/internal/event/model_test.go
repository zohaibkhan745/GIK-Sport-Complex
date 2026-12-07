package event

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCreateEventInput_Validate(t *testing.T) {
	facID := uuid.New()
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)

	t.Run("valid input normalizes whitespace and optional blanks", func(t *testing.T) {
		org := "  Sports Society  "
		emptyDesc := "   "
		in := CreateEventInput{
			FacilityID:  facID,
			Title:       "  Annual Padel Open  ",
			Organizer:   &org,
			Description: &emptyDesc,
			StartTime:   start,
			EndTime:     end,
		}
		if err := in.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if in.Title != "Annual Padel Open" {
			t.Errorf("expected trimmed title, got %q", in.Title)
		}
		if in.Organizer == nil || *in.Organizer != "Sports Society" {
			t.Errorf("expected trimmed organizer, got %v", in.Organizer)
		}
		if in.Description != nil {
			t.Errorf("expected blank description normalized to nil, got %q", *in.Description)
		}
	})

	t.Run("rejects missing facility, blank title, oversized title, and inverted times", func(t *testing.T) {
		cases := []struct {
			name string
			in   CreateEventInput
		}{
			{"nil facilityId", CreateEventInput{Title: "Event", StartTime: start, EndTime: end}},
			{"blank title", CreateEventInput{FacilityID: facID, Title: "  ", StartTime: start, EndTime: end}},
			{"oversized title", CreateEventInput{FacilityID: facID, Title: strings.Repeat("a", 256), StartTime: start, EndTime: end}},
			{"equal times", CreateEventInput{FacilityID: facID, Title: "Event", StartTime: start, EndTime: start}},
			{"end before start", CreateEventInput{FacilityID: facID, Title: "Event", StartTime: end, EndTime: start}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.in.Validate()
				if !errors.Is(err, ErrInvalidInput) {
					t.Errorf("expected ErrInvalidInput, got %v", err)
				}
			})
		}
	})
}
