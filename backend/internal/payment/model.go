package payment

import (
	"time"

	"github.com/google/uuid"
)

// TopUpIntent models a row in giki_sports.payment_topup_intents.
type TopUpIntent struct {
	ID                  uuid.UUID
	UserID              uuid.UUID
	Provider            string
	TxnRefNo            string
	AmountPaisa         int64
	Currency            string
	Status              IntentStatus
	GatewayRRN          *string
	ResponseCode        *string
	ResponseMessage     *string
	WalletTransactionID *uuid.UUID
	CompletedAt         *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// InitiateTopUpResult bundles the persisted intent and signed gateway checkout parameters.
type InitiateTopUpResult struct {
	Intent   *TopUpIntent
	Checkout *InitiateResponse
}

// CallbackProcessResult summarizes the idempotent outcome of processing a verified gateway callback.
type CallbackProcessResult struct {
	IntentID            uuid.UUID
	TxnRefNo            string
	Status              IntentStatus
	WalletTransactionID *uuid.UUID
	AmountPaisa         int64
	AlreadyCredited     bool
}
