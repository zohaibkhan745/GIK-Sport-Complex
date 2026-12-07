package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type intentRepository interface {
	CreateIntent(ctx context.Context, userID uuid.UUID, provider, txnRefNo string, amountPaisa int64, currency string) (*TopUpIntent, error)
	ListIntentsByUser(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error)
	ProcessCallbackTx(ctx context.Context, verified *VerifiedCallback, ipAddress, userAgent string) (*CallbackProcessResult, error)
}

// Service coordinates PaymentGateway adapters with top-up intent persistence and idempotent settlement.
type Service struct {
	repo    intentRepository
	gateway PaymentGateway
	nowFn   func() time.Time
}

// NewService constructs a payment Service using the provided repository and PaymentGateway adapter.
func NewService(repo intentRepository, gateway PaymentGateway) *Service {
	return &Service{
		repo:    repo,
		gateway: gateway,
		nowFn:   time.Now,
	}
}

// InitiateTopUp validates input, signs a gateway checkout request, and persists a PENDING intent.
func (s *Service) InitiateTopUp(ctx context.Context, userID uuid.UUID, amountPaisa int64, description string) (*InitiateTopUpResult, error) {
	if userID == uuid.Nil {
		return nil, ErrUserNotFound
	}
	if amountPaisa <= 0 {
		return nil, ErrInvalidAmount
	}

	txnRefNo, err := s.generateTxnRefNo()
	if err != nil {
		return nil, err
	}

	desc := strings.TrimSpace(description)
	if desc == "" {
		desc = "GIKI Sports Complex Wallet Top-Up"
	}

	checkout, err := s.gateway.InitiateTopUp(ctx, InitiateRequest{
		TxnRefNo:    txnRefNo,
		AmountPaisa: amountPaisa,
		Currency:    "PKR",
		Description: desc,
		BillRef:     txnRefNo,
	})
	if err != nil {
		return nil, err
	}

	intent, err := s.repo.CreateIntent(ctx, userID, s.gateway.ProviderName(), txnRefNo, amountPaisa, "PKR")
	if err != nil {
		return nil, err
	}

	return &InitiateTopUpResult{
		Intent:   intent,
		Checkout: checkout,
	}, nil
}

// ListMyIntents returns recent payment top-up intents belonging strictly to userID.
func (s *Service) ListMyIntents(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error) {
	if userID == uuid.Nil {
		return nil, ErrUserNotFound
	}
	return s.repo.ListIntentsByUser(ctx, userID)
}

// HandleCallback authenticates the provider signature before executing atomic ledger reconciliation.
// Invalid signatures, merchant mismatches, or malformed payloads fail closed prior to database credit logic.
func (s *Service) HandleCallback(ctx context.Context, payload map[string]string, ipAddress, userAgent string) (*CallbackProcessResult, error) {
	verified, err := s.gateway.VerifyCallback(ctx, payload)
	if err != nil {
		return nil, err
	}
	return s.repo.ProcessCallbackTx(ctx, verified, ipAddress, userAgent)
}

func (s *Service) generateTxnRefNo() (string, error) {
	var entropy [3]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", fmt.Errorf("failed generating transaction reference: %w", err)
	}
	stamp := s.nowFn().In(pktLocation).Format("060102150405")
	return "T" + stamp + strings.ToUpper(hex.EncodeToString(entropy[:])), nil
}
