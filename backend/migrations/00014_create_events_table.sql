-- +goose Up
-- Module 7 (FR-08, QR-05, FR-09): Create campus athletic event reservations table.
-- Supports facility blockouts with atomic detection, cancellation, and wallet refunding
-- of overlapping Padel bookings.

CREATE TABLE IF NOT EXISTS giki_sports.events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    facility_id UUID NOT NULL,
    title VARCHAR(255) NOT NULL,
    organizer VARCHAR(255),
    description TEXT,
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'SCHEDULED',
    created_by UUID NOT NULL,
    cancelled_by UUID,
    cancelled_at TIMESTAMPTZ,
    cancellation_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT fk_events_facility FOREIGN KEY (facility_id) REFERENCES giki_sports.facilities(id) ON DELETE RESTRICT,
    CONSTRAINT fk_events_created_by FOREIGN KEY (created_by) REFERENCES giki_sports.users(id) ON DELETE RESTRICT,
    CONSTRAINT fk_events_cancelled_by FOREIGN KEY (cancelled_by) REFERENCES giki_sports.users(id) ON DELETE SET NULL,
    CONSTRAINT chk_events_title_nonempty CHECK (length(trim(title)) > 0),
    CONSTRAINT chk_events_time_valid CHECK (start_time < end_time),
    CONSTRAINT chk_events_status_valid CHECK (status IN ('SCHEDULED', 'CANCELLED')),
    CONSTRAINT chk_events_cancel_consistency CHECK (
        (status = 'CANCELLED' AND cancelled_at IS NOT NULL) OR
        (status != 'CANCELLED')
    ),
    CONSTRAINT chk_events_updated_after_created CHECK (updated_at >= created_at)
);

CREATE INDEX IF NOT EXISTS idx_events_facility_scheduled_window
    ON giki_sports.events (facility_id, start_time, end_time)
    WHERE status = 'SCHEDULED';

CREATE INDEX IF NOT EXISTS idx_events_status_start
    ON giki_sports.events (status, start_time);

-- +goose Down
DROP TABLE IF EXISTS giki_sports.events RESTRICT;
