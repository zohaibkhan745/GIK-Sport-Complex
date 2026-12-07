package payment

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

	"giki-sports-backend/internal/wallet"
)

const jazzCashClearingWalletName = "JazzCash Clearing"

type walletLedger interface {
	FindOrCreateSystemWalletTx(ctx context.Context, tx pgx.Tx, name string, wType wallet.WalletType, currency string) (uuid.UUID, error)
	FindOrCreatePersonalWalletTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (uuid.UUID, error)
	PostTransactionTx(ctx context.Context, tx pgx.Tx, params wallet.TransferParams) (*wallet.PostResult, error)
}

// Repository persists payment top-up intents and executes atomic wallet credit settlement.
type Repository struct {
	pool      *pgxpool.Pool
	walletSvc walletLedger
}

// NewRepository creates a Repository backed by PostgreSQL and the shared wallet double-entry service.
func NewRepository(pool *pgxpool.Pool, walletSvc walletLedger) *Repository {
	return &Repository{
		pool:      pool,
		walletSvc: walletSvc,
	}
}

// CreateIntent inserts a new PENDING payment_topup_intents row for an existing user.
func (r *Repository) CreateIntent(ctx context.Context, userID uuid.UUID, provider, txnRefNo string, amountPaisa int64, currency string) (*TopUpIntent, error) {
	if userID == uuid.Nil {
		return nil, ErrUserNotFound
	}
	if amountPaisa <= 0 {
		return nil, ErrInvalidAmount
	}
	if currency == "" {
		currency = "PKR"
	}

	var intent TopUpIntent
	var statusStr string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO giki_sports.payment_topup_intents (user_id, provider, txn_ref_no, amount_paisa, currency, status)
		VALUES ($1, $2, $3, $4, $5, 'PENDING')
		RETURNING id, user_id, provider, txn_ref_no, amount_paisa, currency, status,
		          gateway_rrn, response_code, response_message, wallet_transaction_id,
		          completed_at, created_at, updated_at;
	`, userID, provider, txnRefNo, amountPaisa, currency).Scan(
		&intent.ID,
		&intent.UserID,
		&intent.Provider,
		&intent.TxnRefNo,
		&intent.AmountPaisa,
		&intent.Currency,
		&statusStr,
		&intent.GatewayRRN,
		&intent.ResponseCode,
		&intent.ResponseMessage,
		&intent.WalletTransactionID,
		&intent.CompletedAt,
		&intent.CreatedAt,
		&intent.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to create payment intent: %w", err)
	}
	intent.Status = IntentStatus(statusStr)
	return &intent, nil
}

// ListIntentsByUser returns up to 50 recent payment top-up intents belonging strictly to userID.
func (r *Repository) ListIntentsByUser(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, provider, txn_ref_no, amount_paisa, currency, status,
		       gateway_rrn, response_code, response_message, wallet_transaction_id,
		       completed_at, created_at, updated_at
		FROM giki_sports.payment_topup_intents
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 50;
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list user payment intents: %w", err)
	}
	defer rows.Close()

	intents := make([]TopUpIntent, 0)
	for rows.Next() {
		var intent TopUpIntent
		var statusStr string
		if err := rows.Scan(
			&intent.ID,
			&intent.UserID,
			&intent.Provider,
			&intent.TxnRefNo,
			&intent.AmountPaisa,
			&intent.Currency,
			&statusStr,
			&intent.GatewayRRN,
			&intent.ResponseCode,
			&intent.ResponseMessage,
			&intent.WalletTransactionID,
			&intent.CompletedAt,
			&intent.CreatedAt,
			&intent.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan payment intent: %w", err)
		}
		intent.Status = IntentStatus(statusStr)
		intents = append(intents, intent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating payment intents: %w", err)
	}
	return intents, nil
}

// ProcessCallbackTx atomically reconciles a cryptographically verified gateway callback against payment_topup_intents.
// Locks the intent FOR UPDATE to serialize concurrent webhook deliveries, verifies exact amount and provider match,
// and ensures double-entry wallet crediting + audit logging execute atomically at most once.
func (r *Repository) ProcessCallbackTx(ctx context.Context, verified *VerifiedCallback, ipAddress, userAgent string) (*CallbackProcessResult, error) {
	if verified == nil {
		return nil, ErrInvalidCallbackPayload
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("failed to begin payment callback transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	intent, err := lockAndValidateIntentTx(ctx, tx, verified)
	if err != nil {
		return nil, err
	}

	if intent.Status == IntentStatusSucceeded {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("failed to commit idempotent settled callback: %w", err)
		}
		return &CallbackProcessResult{
			IntentID:            intent.ID,
			TxnRefNo:            intent.TxnRefNo,
			Status:              IntentStatusSucceeded,
			WalletTransactionID: intent.WalletTransactionID,
			AmountPaisa:         intent.AmountPaisa,
			AlreadyCredited:     true,
		}, nil
	}

	switch verified.Status {
	case GatewayStatusPending:
		return settlePendingOrFailedIntentTx(ctx, tx, intent, verified, false)
	case GatewayStatusFailed:
		return settlePendingOrFailedIntentTx(ctx, tx, intent, verified, true)
	case GatewayStatusSuccess:
		return r.settleSucceededIntentTx(ctx, tx, intent, verified, ipAddress, userAgent)
	default:
		return nil, ErrInvalidCallbackPayload
	}
}

func lockAndValidateIntentTx(ctx context.Context, tx pgx.Tx, verified *VerifiedCallback) (*TopUpIntent, error) {
	var intent TopUpIntent
	var statusStr string
	err := tx.QueryRow(ctx, `
		SELECT id, user_id, provider, txn_ref_no, amount_paisa, currency, status,
		       gateway_rrn, response_code, response_message, wallet_transaction_id,
		       completed_at, created_at, updated_at
		FROM giki_sports.payment_topup_intents
		WHERE txn_ref_no = $1
		FOR UPDATE;
	`, verified.TxnRefNo).Scan(
		&intent.ID, &intent.UserID, &intent.Provider, &intent.TxnRefNo,
		&intent.AmountPaisa, &intent.Currency, &statusStr, &intent.GatewayRRN,
		&intent.ResponseCode, &intent.ResponseMessage, &intent.WalletTransactionID,
		&intent.CompletedAt, &intent.CreatedAt, &intent.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrIntentNotFound
		}
		return nil, fmt.Errorf("failed to lock payment intent: %w", err)
	}
	intent.Status = IntentStatus(statusStr)

	if intent.Provider != verified.Provider {
		return nil, ErrInvalidIntentState
	}
	if intent.AmountPaisa != verified.AmountPaisa {
		return nil, ErrAmountMismatch
	}
	return &intent, nil
}

func settlePendingOrFailedIntentTx(ctx context.Context, tx pgx.Tx, intent *TopUpIntent, verified *VerifiedCallback, isFailure bool) (*CallbackProcessResult, error) {
	targetStatus := IntentStatusPending
	if isFailure {
		targetStatus = IntentStatusFailed
	}
	if !isFailure && intent.Status == IntentStatusFailed {
		return nil, ErrInvalidIntentState
	}
	if intent.Status == IntentStatusPending {
		if _, err := tx.Exec(ctx, `
			UPDATE giki_sports.payment_topup_intents
			SET status = $2,
			    gateway_rrn = COALESCE(NULLIF($3, ''), gateway_rrn),
			    response_code = $4,
			    response_message = $5,
			    updated_at = now()
			WHERE id = $1;
		`, intent.ID, string(targetStatus), verified.GatewayRRN, verified.ResponseCode, verified.ResponseMessage); err != nil {
			return nil, fmt.Errorf("failed to update payment intent status %s: %w", targetStatus, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit %s callback: %w", targetStatus, err)
	}
	return &CallbackProcessResult{
		IntentID:        intent.ID,
		TxnRefNo:        intent.TxnRefNo,
		Status:          targetStatus,
		AmountPaisa:     intent.AmountPaisa,
		AlreadyCredited: false,
	}, nil
}

func (r *Repository) settleSucceededIntentTx(ctx context.Context, tx pgx.Tx, intent *TopUpIntent, verified *VerifiedCallback, ipAddress, userAgent string) (*CallbackProcessResult, error) {
	if intent.Status == IntentStatusFailed {
		return nil, ErrInvalidIntentState
	}
	clearingWalletID, err := r.walletSvc.FindOrCreateSystemWalletTx(ctx, tx, jazzCashClearingWalletName, wallet.WalletTypeLiability, intent.Currency)
	if err != nil {
		return nil, err
	}
	personalWalletID, err := r.walletSvc.FindOrCreatePersonalWalletTx(ctx, tx, intent.UserID)
	if err != nil {
		return nil, err
	}

	postRes, err := r.walletSvc.PostTransactionTx(ctx, tx, wallet.TransferParams{
		SenderWalletID:   clearingWalletID,
		ReceiverWalletID: personalWalletID,
		Amount:           intent.AmountPaisa,
		Type:             "JAZZCASH_TOPUP",
		ReferenceID:      "jazzcash:" + intent.TxnRefNo,
		Description:      fmt.Sprintf("JazzCash wallet top-up (%s)", intent.TxnRefNo),
	})
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE giki_sports.payment_topup_intents
		SET status = 'SUCCEEDED', gateway_rrn = NULLIF($2, ''), response_code = $3,
		    response_message = $4, wallet_transaction_id = $5,
		    completed_at = COALESCE(completed_at, now()), updated_at = now()
		WHERE id = $1;
	`, intent.ID, verified.GatewayRRN, verified.ResponseCode, verified.ResponseMessage, postRes.TransactionID); err != nil {
		return nil, fmt.Errorf("failed to mark payment intent succeeded: %w", err)
	}

	if !postRes.AlreadyPosted {
		if err := insertPaymentCreditAuditTx(ctx, tx, intent, verified, personalWalletID, postRes.TransactionID, ipAddress, userAgent); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit payment credit transaction: %w", err)
	}

	txID := postRes.TransactionID
	return &CallbackProcessResult{
		IntentID:            intent.ID,
		TxnRefNo:            intent.TxnRefNo,
		Status:              IntentStatusSucceeded,
		WalletTransactionID: &txID,
		AmountPaisa:         intent.AmountPaisa,
		AlreadyCredited:     postRes.AlreadyPosted,
	}, nil
}

func insertPaymentCreditAuditTx(ctx context.Context, tx pgx.Tx, intent *TopUpIntent, verified *VerifiedCallback, walletID, walletTxID uuid.UUID, ipAddress, userAgent string) error {
	detailsBytes, err := json.Marshal(map[string]any{
		"provider": intent.Provider, "txn_ref_no": intent.TxnRefNo,
		"wallet_transaction_id": walletTxID.String(), "wallet_id": walletID.String(),
		"amount_paisa": intent.AmountPaisa, "currency": intent.Currency,
		"gateway_rrn": verified.GatewayRRN, "response_code": verified.ResponseCode,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal payment audit details: %w", err)
	}
	var ipVal, uaVal any
	if ip := strings.TrimSpace(ipAddress); ip != "" {
		if len(ip) > 45 {
			ip = ip[:45]
		}
		ipVal = ip
	}
	if ua := strings.TrimSpace(userAgent); ua != "" {
		uaVal = ua
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO giki_sports.audit_logs (actor_id, action, target_type, target_id, details, ip_address, user_agent, status)
		VALUES ($1, 'payment.jazzcash_credit', 'payment_topup_intent', $2, $3, $4, $5, 'SUCCESS');
	`, intent.UserID, intent.ID, string(detailsBytes), ipVal, uaVal); err != nil {
		return fmt.Errorf("failed to record payment credit audit log: %w", err)
	}
	return nil
}
