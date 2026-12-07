package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"giki-sports-backend/internal/wallet"
)

// Repository defines storage operations for campus events and atomic clash resolution.
type Repository interface {
	ListPublicEvents(ctx context.Context, facilityID *uuid.UUID, from, to *time.Time, limit, offset int) ([]Event, error)
	ListAdminEvents(ctx context.Context, facilityID *uuid.UUID, status *EventStatus, limit, offset int) ([]Event, error)
	PreviewConflicts(ctx context.Context, facilityID uuid.UUID, startTime, endTime time.Time) ([]ConflictingBookingPreview, error)
	CreateEventWithClashResolution(ctx context.Context, input CreateEventInput, audit AuditParams, now time.Time) (*CreateEventResult, error)
	CancelEvent(ctx context.Context, eventID uuid.UUID, audit AuditParams, reason string, now time.Time) (*Event, int64, error)
}

// PostgresRepository implements Repository backed by PostgreSQL and wallet.Service.
type PostgresRepository struct {
	pool             *pgxpool.Pool
	walletSvc        *wallet.Service
	beforeCommitHook func(ctx context.Context)
	failAuditForTest bool
}

// NewRepository creates a PostgresRepository for event persistence and atomic clash refunds.
func NewRepository(pool *pgxpool.Pool, walletSvc *wallet.Service) *PostgresRepository {
	return &PostgresRepository{
		pool:      pool,
		walletSvc: walletSvc,
	}
}

// SetFailAuditForTest enables simulated audit log failures for atomic rollback testing.
func (r *PostgresRepository) SetFailAuditForTest(fail bool) {
	r.failAuditForTest = fail
}

// SetBeforeCommitHook registers an optional hook executed right before transaction commit in tests.
func (r *PostgresRepository) SetBeforeCommitHook(fn func(ctx context.Context)) {
	r.beforeCommitHook = fn
}

func clampPage(limit, offset int) (int, int) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// ListPublicEvents retrieves scheduled events optionally filtered by facility and time overlap.
func (r *PostgresRepository) ListPublicEvents(ctx context.Context, facilityID *uuid.UUID, from, to *time.Time, limit, offset int) ([]Event, error) {
	limit, offset = clampPage(limit, offset)

	const query = `
		SELECT
			e.id, e.facility_id, f.slug, f.name,
			e.title, e.organizer, e.description,
			e.start_time, e.end_time, e.status,
			e.created_by, e.cancelled_by, e.cancelled_at, e.cancellation_reason,
			e.created_at, e.updated_at
		FROM giki_sports.events e
		JOIN giki_sports.facilities f ON e.facility_id = f.id
		WHERE e.status = 'SCHEDULED'
		  AND ($1::uuid IS NULL OR e.facility_id = $1)
		  AND ($2::timestamptz IS NULL OR e.end_time > $2)
		  AND ($3::timestamptz IS NULL OR e.start_time < $3)
		ORDER BY e.start_time ASC, e.id ASC
		LIMIT $4 OFFSET $5;
	`
	rows, err := r.pool.Query(ctx, query, facilityID, from, to, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list public events: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// ListAdminEvents retrieves all events optionally filtered by facility and status.
func (r *PostgresRepository) ListAdminEvents(ctx context.Context, facilityID *uuid.UUID, status *EventStatus, limit, offset int) ([]Event, error) {
	limit, offset = clampPage(limit, offset)

	var statusParam *string
	if status != nil {
		s := string(*status)
		statusParam = &s
	}

	const query = `
		SELECT
			e.id, e.facility_id, f.slug, f.name,
			e.title, e.organizer, e.description,
			e.start_time, e.end_time, e.status,
			e.created_by, e.cancelled_by, e.cancelled_at, e.cancellation_reason,
			e.created_at, e.updated_at
		FROM giki_sports.events e
		JOIN giki_sports.facilities f ON e.facility_id = f.id
		WHERE ($1::uuid IS NULL OR e.facility_id = $1)
		  AND ($2::text IS NULL OR e.status = $2)
		ORDER BY e.start_time DESC, e.created_at DESC, e.id ASC
		LIMIT $3 OFFSET $4;
	`
	rows, err := r.pool.Query(ctx, query, facilityID, statusParam, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list admin events: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

func scanEvents(rows pgx.Rows) ([]Event, error) {
	events := make([]Event, 0)
	for rows.Next() {
		var e Event
		var rawStatus string
		if err := rows.Scan(
			&e.ID, &e.FacilityID, &e.FacilitySlug, &e.FacilityName,
			&e.Title, &e.Organizer, &e.Description,
			&e.StartTime, &e.EndTime, &rawStatus,
			&e.CreatedBy, &e.CancelledBy, &e.CancelledAt, &e.CancellationReason,
			&e.CreatedAt, &e.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan event row: %w", err)
		}
		e.Status = EventStatus(rawStatus)
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("event rows iteration error: %w", err)
	}
	return events, nil
}

// PreviewConflicts returns active confirmed/checked-in bookings that overlap [startTime, endTime) on facilityID.
func (r *PostgresRepository) PreviewConflicts(ctx context.Context, facilityID uuid.UUID, startTime, endTime time.Time) ([]ConflictingBookingPreview, error) {
	// Verify facility exists
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM giki_sports.facilities WHERE id = $1);`, facilityID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("failed to verify facility %s: %w", facilityID, err)
	}
	if !exists {
		return nil, ErrFacilityNotFound
	}

	const query = `
		SELECT
			b.id,
			b.slot_id,
			b.user_id,
			u.email,
			u.display_name,
			s.start_time,
			s.end_time,
			b.fee_paisa
		FROM giki_sports.padel_bookings b
		JOIN giki_sports.padel_slots s ON b.slot_id = s.id
		JOIN giki_sports.users u ON b.user_id = u.id
		WHERE s.facility_id = $1
		  AND s.start_time < $2
		  AND s.end_time > $3
		  AND b.status IN ('CONFIRMED', 'CHECKED_IN')
		ORDER BY s.start_time ASC, b.id ASC;
	`
	rows, err := r.pool.Query(ctx, query, facilityID, endTime, startTime)
	if err != nil {
		return nil, fmt.Errorf("failed to preview event conflicts: %w", err)
	}
	defer rows.Close()

	previews := make([]ConflictingBookingPreview, 0)
	for rows.Next() {
		var p ConflictingBookingPreview
		if err := rows.Scan(
			&p.BookingID, &p.SlotID, &p.UserID, &p.UserEmail, &p.UserName,
			&p.StartTime, &p.EndTime, &p.FeePaisa,
		); err != nil {
			return nil, fmt.Errorf("failed to scan conflict preview row: %w", err)
		}
		previews = append(previews, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("conflict preview iteration error: %w", err)
	}
	return previews, nil
}

type lockedClashBooking struct {
	ID       uuid.UUID
	SlotID   uuid.UUID
	UserID   uuid.UUID
	Status   string
	FeePaisa int64
}

// CreateEventWithClashResolution atomically creates an event reservation, detects all overlapping slots
// and confirmed Padel bookings, cancels and 100%-refunds those bookings to user wallets, blocks the
// overlapping slots, and records an FR-09 audit trail entry inside one PostgreSQL transaction (FR-08, QR-05).
func (r *PostgresRepository) CreateEventWithClashResolution(
	ctx context.Context,
	input CreateEventInput,
	audit AuditParams,
	now time.Time,
) (*CreateEventResult, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if audit.ActorID == uuid.Nil {
		return nil, &ValidationError{Message: "audit actor ID is required"}
	}
	if r.walletSvc == nil {
		return nil, errors.New("wallet service is uninitialized")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("failed to begin event transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	facSlug, facName, err := lockFacilityAndCheckEventOverlapTx(ctx, tx, input)
	if err != nil {
		return nil, err
	}

	slotIDs, err := lockOverlappingSlotIDsTx(ctx, tx, input.FacilityID, input.StartTime, input.EndTime)
	if err != nil {
		return nil, err
	}

	bookingsToCancel, err := lockCancelableBookingsTx(ctx, tx, slotIDs)
	if err != nil {
		return nil, err
	}

	cancelledSummaries, totalRefund, err := r.refundAndCancelBookingsTx(ctx, tx, bookingsToCancel, input.Title, audit.ActorID, now)
	if err != nil {
		return nil, err
	}

	if err := blockOverlappingSlotsTx(ctx, tx, slotIDs, now); err != nil {
		return nil, err
	}

	ev, err := insertScheduledEventTx(ctx, tx, input, facSlug, facName, audit.ActorID, now)
	if err != nil {
		return nil, err
	}

	if err := r.insertEventCreateAuditTx(ctx, tx, ev, audit, len(slotIDs), cancelledSummaries, totalRefund, now); err != nil {
		return nil, err
	}

	if r.beforeCommitHook != nil {
		r.beforeCommitHook(ctx)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit event creation transaction: %w", err)
	}

	return &CreateEventResult{
		Event:             ev,
		BlockedSlotCount:  len(slotIDs),
		CancelledBookings: cancelledSummaries,
		TotalRefundPaisa:  totalRefund,
	}, nil
}

func lockFacilityAndCheckEventOverlapTx(ctx context.Context, tx pgx.Tx, input CreateEventInput) (string, string, error) {
	var facSlug, facName string
	err := tx.QueryRow(ctx, `
		SELECT slug, name FROM giki_sports.facilities WHERE id = $1 FOR UPDATE;
	`, input.FacilityID).Scan(&facSlug, &facName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", ErrFacilityNotFound
		}
		return "", "", fmt.Errorf("failed to lock facility %s: %w", input.FacilityID, err)
	}

	var overlappingEventID uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT id FROM giki_sports.events
		WHERE facility_id = $1 AND status = 'SCHEDULED' AND start_time < $2 AND end_time > $3
		LIMIT 1;
	`, input.FacilityID, input.EndTime, input.StartTime).Scan(&overlappingEventID)
	if err == nil {
		return "", "", ErrEventOverlap
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", fmt.Errorf("failed to check overlapping events: %w", err)
	}
	return facSlug, facName, nil
}

func lockOverlappingSlotIDsTx(ctx context.Context, tx pgx.Tx, facilityID uuid.UUID, startTime, endTime time.Time) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT id FROM giki_sports.padel_slots
		WHERE facility_id = $1 AND start_time < $2 AND end_time > $3
		ORDER BY id ASC FOR UPDATE;
	`, facilityID, endTime, startTime)
	if err != nil {
		return nil, fmt.Errorf("failed to lock overlapping slots: %w", err)
	}
	defer rows.Close()

	slotIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var sID uuid.UUID
		if err := rows.Scan(&sID); err != nil {
			return nil, fmt.Errorf("failed to scan overlapping slot ID: %w", err)
		}
		slotIDs = append(slotIDs, sID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("overlapping slots iteration error: %w", err)
	}
	return slotIDs, nil
}

func lockCancelableBookingsTx(ctx context.Context, tx pgx.Tx, slotIDs []uuid.UUID) ([]lockedClashBooking, error) {
	if len(slotIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, slot_id, user_id, status, fee_paisa
		FROM giki_sports.padel_bookings
		WHERE slot_id = ANY($1) AND status IN ('CONFIRMED', 'CHECKED_IN')
		ORDER BY id ASC FOR UPDATE;
	`, slotIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to lock overlapping bookings: %w", err)
	}
	defer rows.Close()

	var out []lockedClashBooking
	for rows.Next() {
		var lb lockedClashBooking
		if err := rows.Scan(&lb.ID, &lb.SlotID, &lb.UserID, &lb.Status, &lb.FeePaisa); err != nil {
			return nil, fmt.Errorf("failed to scan overlapping booking: %w", err)
		}
		if lb.Status == "CHECKED_IN" {
			return nil, ErrCheckedInBookingClash
		}
		out = append(out, lb)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("overlapping bookings iteration error: %w", err)
	}
	return out, nil
}

func (r *PostgresRepository) refundAndCancelBookingsTx(
	ctx context.Context,
	tx pgx.Tx,
	bookings []lockedClashBooking,
	eventTitle string,
	actorID uuid.UUID,
	now time.Time,
) ([]CancelledBookingSummary, int64, error) {
	summaries := make([]CancelledBookingSummary, 0, len(bookings))
	if len(bookings) == 0 {
		return summaries, 0, nil
	}
	sysWalletID, err := r.walletSvc.FindOrCreateSystemWalletTx(ctx, tx, "Sports Revenue", wallet.WalletTypeRevenue, "PKR")
	if err != nil {
		return nil, 0, fmt.Errorf("failed to resolve system revenue wallet: %w", err)
	}

	cancelReason := fmt.Sprintf("Automatic event clash cancellation: %s", eventTitle)
	var totalRefund int64
	for _, lb := range bookings {
		userWalletID, err := r.walletSvc.FindPersonalWalletTx(ctx, tx, lb.UserID)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to resolve personal wallet for user %s: %w", lb.UserID, err)
		}
		postResult, err := r.walletSvc.PostTransactionTx(ctx, tx, wallet.TransferParams{
			SenderWalletID:   sysWalletID,
			ReceiverWalletID: userWalletID,
			Amount:           lb.FeePaisa,
			Type:             "PADEL_REFUND",
			ReferenceID:      fmt.Sprintf("padel_refund:%s", lb.ID.String()),
			Description:      fmt.Sprintf("100%% event clash refund for booking %s (%s)", lb.ID.String(), eventTitle),
		})
		if err != nil {
			return nil, 0, fmt.Errorf("failed to refund booking %s: %w", lb.ID, err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE giki_sports.padel_bookings
			SET status = 'CANCELLED', cancelled_at = $2, cancelled_by = $3,
			    cancellation_reason = $4, refund_transaction_id = $5, updated_at = $2
			WHERE id = $1;
		`, lb.ID, now, actorID, cancelReason, postResult.TransactionID); err != nil {
			return nil, 0, fmt.Errorf("failed to cancel booking %s: %w", lb.ID, err)
		}
		summaries = append(summaries, CancelledBookingSummary{
			BookingID: lb.ID, SlotID: lb.SlotID, UserID: lb.UserID,
			FeePaisa: lb.FeePaisa, RefundTransactionID: postResult.TransactionID,
		})
		totalRefund += lb.FeePaisa
	}
	return summaries, totalRefund, nil
}

func blockOverlappingSlotsTx(ctx context.Context, tx pgx.Tx, slotIDs []uuid.UUID, now time.Time) error {
	if len(slotIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE giki_sports.padel_slots
		SET status = 'BLOCKED', holder_id = NULL, hold_expires_at = NULL, updated_at = $2
		WHERE id = ANY($1);
	`, slotIDs, now); err != nil {
		return fmt.Errorf("failed to block overlapping slots: %w", err)
	}
	return nil
}

func insertScheduledEventTx(ctx context.Context, tx pgx.Tx, input CreateEventInput, facSlug, facName string, actorID uuid.UUID, now time.Time) (*Event, error) {
	var ev Event
	var rawStatus string
	err := tx.QueryRow(ctx, `
		INSERT INTO giki_sports.events (
			facility_id, title, organizer, description,
			start_time, end_time, status, created_by, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, 'SCHEDULED', $7, $8, $8)
		RETURNING id, facility_id, title, organizer, description,
		          start_time, end_time, status, created_by,
		          cancelled_by, cancelled_at, cancellation_reason,
		          created_at, updated_at;
	`, input.FacilityID, input.Title, input.Organizer, input.Description,
		input.StartTime.UTC(), input.EndTime.UTC(), actorID, now.UTC(),
	).Scan(
		&ev.ID, &ev.FacilityID, &ev.Title, &ev.Organizer, &ev.Description,
		&ev.StartTime, &ev.EndTime, &rawStatus, &ev.CreatedBy,
		&ev.CancelledBy, &ev.CancelledAt, &ev.CancellationReason,
		&ev.CreatedAt, &ev.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to insert event: %w", err)
	}
	ev.FacilitySlug = facSlug
	ev.FacilityName = facName
	ev.Status = EventStatus(rawStatus)
	return &ev, nil
}

func (r *PostgresRepository) insertEventCreateAuditTx(
	ctx context.Context,
	tx pgx.Tx,
	ev *Event,
	audit AuditParams,
	blockedCount int,
	cancelledSummaries []CancelledBookingSummary,
	totalRefund int64,
	now time.Time,
) error {
	cancelledBookingIDs := make([]string, 0, len(cancelledSummaries))
	for _, c := range cancelledSummaries {
		cancelledBookingIDs = append(cancelledBookingIDs, c.BookingID.String())
	}
	return r.insertAuditLogTx(ctx, tx, audit, "event.create", ev.ID, map[string]interface{}{
		"facility_id":          ev.FacilityID.String(),
		"facility_slug":        ev.FacilitySlug,
		"title":                ev.Title,
		"start_time":           ev.StartTime.UTC().Format(time.RFC3339),
		"end_time":             ev.EndTime.UTC().Format(time.RFC3339),
		"blocked_slots":        blockedCount,
		"cancelled_bookings":   cancelledBookingIDs,
		"total_refunded_paisa": totalRefund,
	}, now)
}

// CancelEvent cancels a scheduled event, unblocks overlapping BLOCKED slots back to AVAILABLE,
// and writes an event.cancel audit log entry within one atomic transaction.
func (r *PostgresRepository) CancelEvent(
	ctx context.Context,
	eventID uuid.UUID,
	audit AuditParams,
	reason string,
	now time.Time,
) (*Event, int64, error) {
	if eventID == uuid.Nil {
		return nil, 0, ErrEventNotFound
	}
	if audit.ActorID == uuid.Nil {
		return nil, 0, &ValidationError{Message: "audit actor ID is required"}
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, 0, fmt.Errorf("failed to begin event cancel transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ev Event
	var rawStatus string
	err = tx.QueryRow(ctx, `
		SELECT
			e.id, e.facility_id, f.slug, f.name,
			e.title, e.organizer, e.description,
			e.start_time, e.end_time, e.status,
			e.created_by, e.created_at
		FROM giki_sports.events e
		JOIN giki_sports.facilities f ON e.facility_id = f.id
		WHERE e.id = $1
		FOR UPDATE OF e;
	`, eventID).Scan(
		&ev.ID, &ev.FacilityID, &ev.FacilitySlug, &ev.FacilityName,
		&ev.Title, &ev.Organizer, &ev.Description,
		&ev.StartTime, &ev.EndTime, &rawStatus,
		&ev.CreatedBy, &ev.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, ErrEventNotFound
		}
		return nil, 0, fmt.Errorf("failed to lock event %s: %w", eventID, err)
	}

	if EventStatus(rawStatus) == EventStatusCancelled {
		return nil, 0, ErrEventAlreadyCancelled
	}

	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		trimmedReason = "Event cancelled by administrator"
	}

	if err := tx.QueryRow(ctx, `
		UPDATE giki_sports.events
		SET status = 'CANCELLED',
		    cancelled_by = $2,
		    cancelled_at = $3,
		    cancellation_reason = $4,
		    updated_at = $3
		WHERE id = $1
		RETURNING status, cancelled_by, cancelled_at, cancellation_reason, updated_at;
	`, eventID, audit.ActorID, now.UTC(), trimmedReason).Scan(
		&rawStatus, &ev.CancelledBy, &ev.CancelledAt, &ev.CancellationReason, &ev.UpdatedAt,
	); err != nil {
		return nil, 0, fmt.Errorf("failed to cancel event %s: %w", eventID, err)
	}
	ev.Status = EventStatus(rawStatus)

	// Unblock any BLOCKED slots within this event's window back to AVAILABLE
	// (only if no other scheduled event covers them).
	tag, err := tx.Exec(ctx, `
		UPDATE giki_sports.padel_slots s
		SET status = 'AVAILABLE',
		    updated_at = $4
		WHERE s.facility_id = $1
		  AND s.start_time < $2
		  AND s.end_time > $3
		  AND s.status = 'BLOCKED'
		  AND NOT EXISTS (
			SELECT 1
			FROM giki_sports.events oe
			WHERE oe.facility_id = s.facility_id
			  AND oe.status = 'SCHEDULED'
			  AND oe.start_time < s.end_time
			  AND oe.end_time > s.start_time
		  );
	`, ev.FacilityID, ev.EndTime, ev.StartTime, now.UTC())
	if err != nil {
		return nil, 0, fmt.Errorf("failed to unblock slots for cancelled event %s: %w", eventID, err)
	}

	auditDetails := map[string]interface{}{
		"facility_id":     ev.FacilityID.String(),
		"title":           ev.Title,
		"reason":          trimmedReason,
		"unblocked_slots": tag.RowsAffected(),
	}
	if err := r.insertAuditLogTx(ctx, tx, audit, "event.cancel", ev.ID, auditDetails, now); err != nil {
		return nil, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, fmt.Errorf("failed to commit event cancel transaction: %w", err)
	}

	return &ev, tag.RowsAffected(), nil
}

func (r *PostgresRepository) insertAuditLogTx(
	ctx context.Context,
	tx pgx.Tx,
	audit AuditParams,
	action string,
	targetID uuid.UUID,
	details map[string]interface{},
	now time.Time,
) error {
	if r.failAuditForTest {
		return errors.New("simulated audit log failure")
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("failed to marshal event audit details: %w", err)
	}

	var ip *string
	if trimmed := strings.TrimSpace(audit.IPAddress); trimmed != "" {
		ip = &trimmed
	}
	var ua *string
	if trimmed := strings.TrimSpace(audit.UserAgent); trimmed != "" {
		ua = &trimmed
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO giki_sports.audit_logs (
			actor_id, action, target_type, target_id, details, ip_address, user_agent, status, created_at
		) VALUES ($1, $2, 'event', $3, $4, $5, $6, 'SUCCESS', $7);
	`, audit.ActorID, action, targetID, detailsJSON, ip, ua, now.UTC())
	if err != nil {
		return fmt.Errorf("failed to insert event audit log: %w", err)
	}
	return nil
}
