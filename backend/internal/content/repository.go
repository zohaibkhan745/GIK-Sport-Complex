package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository defines read and write operations for content items and drafts.
type Repository interface {
	// ListPublishedByKind returns at most the latest 50 published items of the requested kind (announcement or achievement)
	// that have a publication timestamp at or before the current wall-clock instant (published_at <= now()).
	// Drafts and future-dated items are excluded at the SQL level.
	// Results are ordered newest publication first (published_at DESC), with a deterministic id ASC tie-breaker.
	// Returns an empty slice (not nil) when no items match.
	ListPublishedByKind(ctx context.Context, kind Kind) ([]PublishedItem, error)

	// ListDrafts returns at most the latest 50 drafts matching the optional kind filter,
	// ordered by updated_at DESC, id ASC.
	// If kind is empty, drafts of all valid kinds are returned.
	// If kind is non-empty, only drafts of that kind are returned (returns ErrInvalidKind if kind is invalid).
	// Only rows with status = 'draft' are returned; published items are excluded at the SQL level.
	// Initial listing is capped at 50 records; pagination is deferred to future work.
	// Returns an empty slice (not nil) when no matching drafts exist.
	ListDrafts(ctx context.Context, kind Kind) ([]DraftSummary, error)

	// CreateDraft creates a new incomplete or complete draft content item and writes a
	// content.draft.create audit log entry within a single atomic PostgreSQL transaction.
	// Sets creator_id from the trusted actor, status to 'draft', and published_at to NULL.
	// If either the draft insert or audit insert fails, the entire transaction rolls back.
	CreateDraft(ctx context.Context, input CreateDraftInput, audit AuditParams) (*Draft, error)

	// GetDraftByID retrieves a single draft by ID. If the item does not exist, ErrDraftNotFound is returned.
	// If the item exists but is not in draft status (e.g. published), ErrNotADraft is returned.
	GetDraftByID(ctx context.Context, id uuid.UUID) (*Draft, error)

	// DeleteContent deletes an existing draft or published content item by ID and records
	// a content.delete audit log entry within a single atomic PostgreSQL transaction.
	// Returns ErrDraftNotFound if no item matches the given ID, or ErrInvalidInput for invalid inputs.
	DeleteContent(ctx context.Context, id uuid.UUID, audit AuditParams) (*Draft, error)

	// UpdateDraft updates title and content of an existing draft and writes a content.draft.update
	// audit log entry within a single atomic PostgreSQL transaction.
	// Preserves kind, creator_id, and created_at. Enforces the draft condition in the write itself.
	// Returns ErrDraftNotFound if the item does not exist, or ErrNotADraft if it is not a draft.
	UpdateDraft(ctx context.Context, id uuid.UUID, input UpdateDraftInput, audit AuditParams) (*Draft, error)

	// PublishDraft transitions one existing draft to 'published' status and records a content.publish
	// audit log entry within a single atomic PostgreSQL transaction.
	// Locks the target row with FOR UPDATE, validates that title and body are non-blank, sets published_at and updated_at
	// to the current server timestamp, and returns the PublishedItem.
	// If the item does not exist, ErrDraftNotFound is returned.
	// If the item is already published, ErrNotADraft is returned without mutating timestamps or logging an audit entry.
	// If title or content are blank or whitespace-only, ErrIncompleteDraft is returned.
	// If the audit insert fails, the transaction rolls back, leaving the item as an unpublished draft.
	PublishDraft(ctx context.Context, id uuid.UUID, audit AuditParams) (*PublishedItem, error)
}

// PostgresRepository implements Repository using a PostgreSQL connection pool.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// DeleteContent deletes an existing content item (draft or published) and records a content.delete
// audit log entry within a single atomic PostgreSQL transaction.
func (r *PostgresRepository) DeleteContent(ctx context.Context, id uuid.UUID, audit AuditParams) (*Draft, error) {
	if id == uuid.Nil {
		return nil, &DraftValidationError{Message: "content ID is required"}
	}
	if audit.ActorID == uuid.Nil {
		return nil, &DraftValidationError{Message: "audit actor ID is required"}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin content delete transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const deleteSQL = `
		DELETE FROM giki_sports.content_items
		WHERE id = $1
		RETURNING
			id,
			kind,
			title,
			content,
			image_urls,
			status,
			creator_id,
			created_at,
			updated_at,
			published_at;
	`

	var d Draft
	var kindStr string
	err = tx.QueryRow(ctx, deleteSQL, id).Scan(
		&d.ID,
		&kindStr,
		&d.Title,
		&d.Content,
		&d.ImageURLs,
		&d.Status,
		&d.CreatorID,
		&d.CreatedAt,
		&d.UpdatedAt,
		&d.PublishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &DraftNotFoundError{ID: id}
		}
		return nil, fmt.Errorf("failed to delete content item %s: %w", id, err)
	}

	if d.ImageURLs == nil {
		d.ImageURLs = []string{}
	}
	d.Kind = Kind(kindStr)

	if err := insertDraftAuditLog(ctx, tx, audit.ActorID, "content.delete", d.ID, d.Kind, audit); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit content delete transaction: %w", err)
	}

	return &d, nil
}

// NewRepository creates a new PostgresRepository instance backed by the provided pgxpool.Pool.
func NewRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// ListPublishedByKind queries giki_sports.content_items for published items matching the requested kind,
// returning at most the latest 50 items ordered by published_at DESC, id ASC.
func (r *PostgresRepository) ListPublishedByKind(ctx context.Context, kind Kind) ([]PublishedItem, error) {
	if err := ValidateKind(kind); err != nil {
		return nil, err
	}

	const listPublishedSQL = `
		SELECT 
			id, 
			kind, 
			title, 
			content, 
			image_urls,
			published_at
		FROM giki_sports.content_items
		WHERE kind = $1
		  AND status = 'published'
		  AND published_at <= now()
		ORDER BY published_at DESC, id ASC
		LIMIT 50;
	`

	rows, err := r.pool.Query(ctx, listPublishedSQL, string(kind))
	if err != nil {
		return nil, fmt.Errorf("failed to list published %s items: %w", kind, err)
	}
	defer rows.Close()

	items := make([]PublishedItem, 0)
	for rows.Next() {
		var item PublishedItem
		var kindStr string
		if err := rows.Scan(
			&item.ID,
			&kindStr,
			&item.Title,
			&item.Content,
			&item.ImageURLs,
			&item.PublishedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan published %s row: %w", kind, err)
		}
		if item.ImageURLs == nil {
			item.ImageURLs = []string{}
		}
		item.Kind = Kind(kindStr)
		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error during published %s iteration: %w", kind, err)
	}

	return items, nil
}

// ListDrafts queries giki_sports.content_items for draft items (status = 'draft'), optionally filtered by kind.
// Results are ordered by updated_at DESC, id ASC and capped at 50 records. Pagination is deferred to future work.
// Published items are excluded at the SQL level.
func (r *PostgresRepository) ListDrafts(ctx context.Context, kind Kind) ([]DraftSummary, error) {
	var (
		rows pgx.Rows
		err  error
	)

	if kind != "" {
		if err := ValidateKind(kind); err != nil {
			return nil, err
		}
		const listDraftsByKindSQL = `
			SELECT id, kind, title, updated_at
			FROM giki_sports.content_items
			WHERE status = 'draft'
			  AND kind = $1
			ORDER BY updated_at DESC, id ASC
			LIMIT 50;
		`
		rows, err = r.pool.Query(ctx, listDraftsByKindSQL, string(kind))
	} else {
		const listAllDraftsSQL = `
			SELECT id, kind, title, updated_at
			FROM giki_sports.content_items
			WHERE status = 'draft'
			ORDER BY updated_at DESC, id ASC
			LIMIT 50;
		`
		rows, err = r.pool.Query(ctx, listAllDraftsSQL)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list content drafts: %w", err)
	}
	defer rows.Close()

	summaries := make([]DraftSummary, 0)
	for rows.Next() {
		var s DraftSummary
		var kindStr string
		if err := rows.Scan(&s.ID, &kindStr, &s.Title, &s.UpdatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan draft summary row: %w", err)
		}
		s.Kind = Kind(kindStr)
		summaries = append(summaries, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error reading draft summary rows: %w", err)
	}

	return summaries, nil
}

// CreateDraft creates a new draft content item and records a content.draft.create audit log
// within a single atomic PostgreSQL transaction.
func (r *PostgresRepository) CreateDraft(
	ctx context.Context,
	input CreateDraftInput,
	audit AuditParams,
) (*Draft, error) {
	if audit.ActorID == uuid.Nil {
		return nil, &DraftValidationError{Message: "audit actor ID is required"}
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin draft create transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const insertDraftSQL = `
		INSERT INTO giki_sports.content_items (
			kind,
			title,
			content,
			image_urls,
			status,
			creator_id,
			published_at,
			created_at,
			updated_at
		) VALUES (
			$1, $2, $3, $4, 'draft', $5, NULL, now(), now()
		)
		RETURNING 
			id,
			kind,
			title,
			content,
			image_urls,
			status,
			creator_id,
			created_at,
			updated_at,
			published_at;
	`

	var d Draft
	var kindStr string
	err = tx.QueryRow(ctx, insertDraftSQL,
		string(input.Kind),
		input.Title,
		input.Content,
		SanitizeImageURLs(input.ImageURLs),
		audit.ActorID,
	).Scan(
		&d.ID,
		&kindStr,
		&d.Title,
		&d.Content,
		&d.ImageURLs,
		&d.Status,
		&d.CreatorID,
		&d.CreatedAt,
		&d.UpdatedAt,
		&d.PublishedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23503" && pgErr.ConstraintName == "fk_content_items_creator" {
				return nil, fmt.Errorf("creator with ID %s not found: %w", audit.ActorID, err)
			}
			if pgErr.Code == "23514" {
				return nil, &DraftValidationError{Message: fmt.Sprintf("database check constraint failed: %s", pgErr.ConstraintName)}
			}
		}
		return nil, fmt.Errorf("failed to insert draft: %w", err)
	}
	d.Kind = Kind(kindStr)

	// Insert audit record: record actor, target ID, kind, and action.
	// Intentionally omit unpublished title/body from audit log.
	if err := insertDraftAuditLog(ctx, tx, audit.ActorID, "content.draft.create", d.ID, d.Kind, audit); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit draft create transaction: %w", err)
	}

	return &d, nil
}

// GetDraftByID retrieves a single draft by ID. If the item does not exist, ErrDraftNotFound is returned.
// If the item exists but is not in draft status, ErrNotADraft is returned.
func (r *PostgresRepository) GetDraftByID(ctx context.Context, id uuid.UUID) (*Draft, error) {
	if id == uuid.Nil {
		return nil, &DraftValidationError{Message: "draft ID is required"}
	}

	const getDraftSQL = `
		SELECT 
			id,
			kind,
			title,
			content,
			image_urls,
			status,
			creator_id,
			created_at,
			updated_at,
			published_at
		FROM giki_sports.content_items
		WHERE id = $1;
	`

	var d Draft
	var kindStr string
	err := r.pool.QueryRow(ctx, getDraftSQL, id).Scan(
		&d.ID,
		&kindStr,
		&d.Title,
		&d.Content,
		&d.ImageURLs,
		&d.Status,
		&d.CreatorID,
		&d.CreatedAt,
		&d.UpdatedAt,
		&d.PublishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &DraftNotFoundError{ID: id}
		}
		return nil, fmt.Errorf("failed to get draft %s: %w", id, err)
	}

	if d.ImageURLs == nil {
		d.ImageURLs = []string{}
	}

	if d.Status != "draft" {
		return nil, &NotADraftError{ID: id, Status: d.Status}
	}

	d.Kind = Kind(kindStr)
	return &d, nil
}

// UpdateDraft updates title, content, and optional image_urls of an existing draft and writes a content.draft.update audit log
// within a single atomic PostgreSQL transaction.
// Enforces the draft condition in the write itself.
func (r *PostgresRepository) UpdateDraft(
	ctx context.Context,
	id uuid.UUID,
	input UpdateDraftInput,
	audit AuditParams,
) (*Draft, error) {
	if id == uuid.Nil {
		return nil, &DraftValidationError{Message: "draft ID is required"}
	}
	if audit.ActorID == uuid.Nil {
		return nil, &DraftValidationError{Message: "audit actor ID is required"}
	}
	if err := input.Validate(); err != nil {
		return nil, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin draft update transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Execute UPDATE enforcing status = 'draft' in the write itself
	const updateDraftSQL = `
		UPDATE giki_sports.content_items
		SET 
			title = $1,
			content = $2,
			image_urls = $3,
			updated_at = now()
		WHERE id = $4
		  AND status = 'draft'
		RETURNING 
			id,
			kind,
			title,
			content,
			image_urls,
			status,
			creator_id,
			created_at,
			updated_at,
			published_at;
	`

	var d Draft
	var kindStr string
	err = tx.QueryRow(ctx, updateDraftSQL,
		input.Title,
		input.Content,
		SanitizeImageURLs(input.ImageURLs),
		id,
	).Scan(
		&d.ID,
		&kindStr,
		&d.Title,
		&d.Content,
		&d.ImageURLs,
		&d.Status,
		&d.CreatorID,
		&d.CreatedAt,
		&d.UpdatedAt,
		&d.PublishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Row was not updated. Distinguish missing vs. non-draft item
			var currentStatus string
			statusErr := tx.QueryRow(ctx, "SELECT status FROM giki_sports.content_items WHERE id = $1;", id).Scan(&currentStatus)
			if statusErr != nil {
				if errors.Is(statusErr, pgx.ErrNoRows) {
					return nil, &DraftNotFoundError{ID: id}
				}
				return nil, fmt.Errorf("failed to inspect status of content item %s: %w", id, statusErr)
			}
			return nil, &NotADraftError{ID: id, Status: currentStatus}
		}

		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23514" {
				return nil, &DraftValidationError{Message: fmt.Sprintf("database check constraint failed: %s", pgErr.ConstraintName)}
			}
		}
		return nil, fmt.Errorf("failed to update draft %s: %w", id, err)
	}
	d.Kind = Kind(kindStr)

	// Insert audit record: record actor, target ID, kind, and action.
	// Intentionally omit unpublished title/body from audit log.
	if err := insertDraftAuditLog(ctx, tx, audit.ActorID, "content.draft.update", d.ID, d.Kind, audit); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit draft update transaction: %w", err)
	}

	return &d, nil
}

// PublishDraft transitions an existing draft to published status and records a content.publish
// audit log entry within a single atomic PostgreSQL transaction.
func (r *PostgresRepository) PublishDraft(
	ctx context.Context,
	id uuid.UUID,
	audit AuditParams,
) (*PublishedItem, error) {
	if id == uuid.Nil {
		return nil, &DraftValidationError{Message: "content ID is required"}
	}
	if audit.ActorID == uuid.Nil {
		return nil, &DraftValidationError{Message: "audit actor ID is required"}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin publish transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Step 1: Lock the target row and inspect the current version
	const selectForUpdateSQL = `
		SELECT 
			id,
			kind,
			title,
			content,
			status
		FROM giki_sports.content_items
		WHERE id = $1
		FOR UPDATE;
	`

	var currentID uuid.UUID
	var kindStr string
	var titlePtr, contentPtr *string
	var currentStatus string

	err = tx.QueryRow(ctx, selectForUpdateSQL, id).Scan(
		&currentID,
		&kindStr,
		&titlePtr,
		&contentPtr,
		&currentStatus,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &DraftNotFoundError{ID: id}
		}
		return nil, fmt.Errorf("failed to lock content item %s for publish: %w", id, err)
	}

	// Step 2: Ensure item is a draft (already published items are rejected without new timestamp or audit entry)
	if currentStatus != "draft" {
		return nil, &NotADraftError{ID: id, Status: currentStatus}
	}

	// Step 3: Validate completeness (title and content must be non-nil and non-blank)
	if titlePtr == nil || strings.TrimSpace(*titlePtr) == "" {
		return nil, &IncompleteDraftError{
			ID:     id,
			Reason: "title must be provided and cannot be blank or whitespace-only",
		}
	}
	if contentPtr == nil || strings.TrimSpace(*contentPtr) == "" {
		return nil, &IncompleteDraftError{
			ID:     id,
			Reason: "content must be provided and cannot be blank or whitespace-only",
		}
	}

	// Step 4: Update status to published, assigning published_at and updated_at server-side.
	// Preserves ID, kind, creator, title, body, and image_urls.
	const updatePublishSQL = `
		UPDATE giki_sports.content_items
		SET 
			status = 'published',
			published_at = now(),
			updated_at = now()
		WHERE id = $1
		  AND status = 'draft'
		RETURNING 
			id,
			kind,
			title,
			content,
			image_urls,
			published_at;
	`

	var pubItem PublishedItem
	var pubKindStr string
	err = tx.QueryRow(ctx, updatePublishSQL, id).Scan(
		&pubItem.ID,
		&pubKindStr,
		&pubItem.Title,
		&pubItem.Content,
		&pubItem.ImageURLs,
		&pubItem.PublishedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23514" {
				return nil, &DraftValidationError{
					Message: fmt.Sprintf("database check constraint failed: %s", pgErr.ConstraintName),
				}
			}
		}
		return nil, fmt.Errorf("failed to transition draft %s to published: %w", id, err)
	}
	if pubItem.ImageURLs == nil {
		pubItem.ImageURLs = []string{}
	}
	pubItem.Kind = Kind(pubKindStr)

	// Step 5: Insert one content.publish audit entry in the same transaction
	if err := insertDraftAuditLog(ctx, tx, audit.ActorID, "content.publish", pubItem.ID, pubItem.Kind, audit); err != nil {
		return nil, err
	}

	// Step 6: Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit publish transaction: %w", err)
	}

	return &pubItem, nil
}

func insertDraftAuditLog(
	ctx context.Context,
	tx pgx.Tx,
	actorID uuid.UUID,
	action string,
	targetID uuid.UUID,
	kind Kind,
	audit AuditParams,
) error {
	detailsMap := map[string]interface{}{
		"actor_id":  actorID.String(),
		"target_id": targetID.String(),
		"kind":      string(kind),
		"action":    action,
	}
	detailsJSON, err := json.Marshal(detailsMap)
	if err != nil {
		return fmt.Errorf("failed to marshal audit details: %w", err)
	}

	var ip *string
	if trimmedIP := strings.TrimSpace(audit.IPAddress); trimmedIP != "" {
		ip = &trimmedIP
	}
	var ua *string
	if trimmedUA := strings.TrimSpace(audit.UserAgent); trimmedUA != "" {
		ua = &trimmedUA
	}

	const insertAuditSQL = `
		INSERT INTO giki_sports.audit_logs (
			actor_id,
			action,
			target_type,
			target_id,
			details,
			ip_address,
			user_agent,
			status,
			created_at
		) VALUES (
			$1, $2, 'content_item', $3, $4, $5, $6, 'SUCCESS', now()
		);
	`

	_, err = tx.Exec(ctx, insertAuditSQL,
		actorID,
		action,
		targetID,
		detailsJSON,
		ip,
		ua,
	)
	if err != nil {
		return fmt.Errorf("failed to insert audit log for action %q: %w", action, err)
	}

	return nil
}
