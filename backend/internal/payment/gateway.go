package payment

import (
	"context"
	"errors"
)

var (
	// ErrInvalidAmount is returned when a top-up amount is zero or negative.
	ErrInvalidAmount = errors.New("top-up amount must be a positive integer in paisa")

	// ErrInvalidGatewayConfig is returned when required payment gateway credentials are missing or invalid.
	ErrInvalidGatewayConfig = errors.New("payment gateway configuration is invalid")

	// ErrInvalidSignature is returned when a gateway callback is missing or fails HMAC-SHA256 verification.
	ErrInvalidSignature = errors.New("invalid or missing payment gateway signature")

	// ErrMerchantMismatch is returned when callback pp_MerchantID does not match configured merchant credentials.
	ErrMerchantMismatch = errors.New("payment gateway merchant mismatch")

	// ErrAmountMismatch is returned when callback amount does not match the persisted intent amount.
	ErrAmountMismatch = errors.New("callback amount does not match top-up intent")

	// ErrInvalidCallbackPayload is returned when required callback fields are missing or malformed.
	ErrInvalidCallbackPayload = errors.New("malformed payment callback payload")

	// ErrIntentNotFound is returned when the referenced txn_ref_no does not exist.
	ErrIntentNotFound = errors.New("top-up intent not found")

	// ErrInvalidIntentState is returned when a callback attempts an invalid state transition.
	ErrInvalidIntentState = errors.New("invalid top-up intent state transition")

	// ErrUserNotFound is returned when initiating a top-up for a non-existent user.
	ErrUserNotFound = errors.New("user account not found")
)

// GatewayStatus represents the normalized outcome returned by a PaymentGateway adapter.
type GatewayStatus string

const (
	GatewayStatusSuccess GatewayStatus = "SUCCESS"
	GatewayStatusPending GatewayStatus = "PENDING"
	GatewayStatusFailed  GatewayStatus = "FAILED"
)

// IntentStatus represents the lifecycle state persisted in payment_topup_intents.
type IntentStatus string

const (
	IntentStatusPending   IntentStatus = "PENDING"
	IntentStatusSucceeded IntentStatus = "SUCCEEDED"
	IntentStatusFailed    IntentStatus = "FAILED"
)

// InitiateRequest holds the canonical parameters passed to a PaymentGateway adapter.
type InitiateRequest struct {
	TxnRefNo    string
	AmountPaisa int64
	Currency    string
	Description string
	ReturnURL   string
	BillRef     string
}

// InitiateResponse holds the signed redirect/form-POST payload produced by a PaymentGateway adapter.
type InitiateResponse struct {
	Provider  string
	TxnRefNo  string
	ActionURL string
	Method    string
	Fields    map[string]string
}

// VerifiedCallback represents a cryptographically authenticated callback payload from a PaymentGateway.
type VerifiedCallback struct {
	Provider        string
	TxnRefNo        string
	AmountPaisa     int64
	Status          GatewayStatus
	ResponseCode    string
	ResponseMessage string
	GatewayRRN      string
}

// PaymentGateway abstracts external payment provider protocols behind a narrow domain port (QR-12).
type PaymentGateway interface {
	ProviderName() string
	InitiateTopUp(ctx context.Context, req InitiateRequest) (*InitiateResponse, error)
	VerifyCallback(ctx context.Context, payload map[string]string) (*VerifiedCallback, error)
}
