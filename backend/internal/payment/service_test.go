package payment

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type memoryPaymentRepo struct {
	mu           sync.Mutex
	intentsByRef map[string]*TopUpIntent
	userBalance  map[uuid.UUID]int64
	creditCalls  int
}

func newMemoryPaymentRepo() *memoryPaymentRepo {
	return &memoryPaymentRepo{
		intentsByRef: make(map[string]*TopUpIntent),
		userBalance:  make(map[uuid.UUID]int64),
	}
}

func (m *memoryPaymentRepo) CreateIntent(_ context.Context, userID uuid.UUID, provider, txnRefNo string, amountPaisa int64, currency string) (*TopUpIntent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	intent := &TopUpIntent{
		ID:          uuid.New(),
		UserID:      userID,
		Provider:    provider,
		TxnRefNo:    txnRefNo,
		AmountPaisa: amountPaisa,
		Currency:    currency,
		Status:      IntentStatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	cp := *intent
	m.intentsByRef[txnRefNo] = &cp
	return intent, nil
}

func (m *memoryPaymentRepo) ListIntentsByUser(_ context.Context, userID uuid.UUID) ([]TopUpIntent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TopUpIntent, 0)
	for _, intent := range m.intentsByRef {
		if intent.UserID == userID {
			out = append(out, *intent)
		}
	}
	return out, nil
}

func (m *memoryPaymentRepo) ProcessCallbackTx(_ context.Context, verified *VerifiedCallback, _, _ string) (*CallbackProcessResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	intent, ok := m.intentsByRef[verified.TxnRefNo]
	if !ok {
		return nil, ErrIntentNotFound
	}
	if intent.Provider != verified.Provider {
		return nil, ErrInvalidIntentState
	}
	if intent.AmountPaisa != verified.AmountPaisa {
		return nil, ErrAmountMismatch
	}
	if intent.Status == IntentStatusSucceeded {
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
	case GatewayStatusFailed:
		intent.Status = IntentStatusFailed
		return &CallbackProcessResult{
			IntentID:        intent.ID,
			TxnRefNo:        intent.TxnRefNo,
			Status:          IntentStatusFailed,
			AmountPaisa:     intent.AmountPaisa,
			AlreadyCredited: false,
		}, nil
	case GatewayStatusPending:
		return &CallbackProcessResult{
			IntentID:        intent.ID,
			TxnRefNo:        intent.TxnRefNo,
			Status:          IntentStatusPending,
			AmountPaisa:     intent.AmountPaisa,
			AlreadyCredited: false,
		}, nil
	case GatewayStatusSuccess:
		if intent.Status == IntentStatusFailed {
			return nil, ErrInvalidIntentState
		}
		txID := uuid.New()
		now := time.Now().UTC()
		intent.Status = IntentStatusSucceeded
		intent.WalletTransactionID = &txID
		intent.CompletedAt = &now
		m.creditCalls++
		m.userBalance[intent.UserID] += intent.AmountPaisa
		return &CallbackProcessResult{
			IntentID:            intent.ID,
			TxnRefNo:            intent.TxnRefNo,
			Status:              IntentStatusSucceeded,
			WalletTransactionID: &txID,
			AmountPaisa:         intent.AmountPaisa,
			AlreadyCredited:     false,
		}, nil
	default:
		return nil, ErrInvalidCallbackPayload
	}
}

func TestService_TwentyReplaysCreditExactlyOnce_QR04(t *testing.T) {
	adapter, err := NewJazzCashAdapter(testJazzCashConfig())
	if err != nil {
		t.Fatalf("NewJazzCashAdapter failed: %v", err)
	}
	repo := newMemoryPaymentRepo()
	svc := NewService(repo, adapter)

	userID := uuid.New()
	initRes, err := svc.InitiateTopUp(context.Background(), userID, 75000, "JazzCash Credit")
	if err != nil {
		t.Fatalf("InitiateTopUp failed: %v", err)
	}

	callback := map[string]string{
		"pp_MerchantID":           "MC_GIKI_TEST",
		"pp_TxnRefNo":             initRes.Intent.TxnRefNo,
		"pp_Amount":               "75000",
		"pp_TxnCurrency":          "PKR",
		"pp_ResponseCode":         "000",
		"pp_ResponseMessage":      "Approved",
		"pp_RetreivalReferenceNo": "RRN-REPLAY-1",
	}
	callback["pp_SecureHash"] = adapter.ComputeSecureHash(callback)

	var wg sync.WaitGroup
	results := make(chan *CallbackProcessResult, 20)
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.HandleCallback(context.Background(), callback, "127.0.0.1", "WebhookClient")
			if err != nil {
				errs <- err
				return
			}
			results <- res
		}()
	}
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("unexpected callback error during replay: %v", err)
	}

	freshCredits := 0
	for res := range results {
		if res.Status != IntentStatusSucceeded {
			t.Fatalf("expected SUCCEEDED status, got %s", res.Status)
		}
		if !res.AlreadyCredited {
			freshCredits++
		}
	}

	if freshCredits != 1 {
		t.Fatalf("expected exactly 1 fresh credit across 20 replays, got %d", freshCredits)
	}
	if repo.creditCalls != 1 || repo.userBalance[userID] != 75000 {
		t.Fatalf("QR-04 VIOLATION: creditCalls=%d balance=%d (want 1 and 75000)", repo.creditCalls, repo.userBalance[userID])
	}
}

func TestService_ForgedTamperedAndFailedCallbacksProduceZeroCredits(t *testing.T) {
	adapter, _ := NewJazzCashAdapter(testJazzCashConfig())
	repo := newMemoryPaymentRepo()
	svc := NewService(repo, adapter)

	userID := uuid.New()
	initRes, err := svc.InitiateTopUp(context.Background(), userID, 50000, "Topup")
	if err != nil {
		t.Fatalf("InitiateTopUp failed: %v", err)
	}

	// 1. Forged signature -> ErrInvalidSignature, 0 credits
	forged := map[string]string{
		"pp_MerchantID":   "MC_GIKI_TEST",
		"pp_TxnRefNo":     initRes.Intent.TxnRefNo,
		"pp_Amount":       "50000",
		"pp_ResponseCode": "000",
		"pp_SecureHash":   "0000000000000000000000000000000000000000000000000000000000000000",
	}
	if _, err := svc.HandleCallback(context.Background(), forged, "", ""); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}

	// 2. Signed with valid key but tampered amount compared to intent -> ErrAmountMismatch, 0 credits
	tamperedAmt := map[string]string{
		"pp_MerchantID":   "MC_GIKI_TEST",
		"pp_TxnRefNo":     initRes.Intent.TxnRefNo,
		"pp_Amount":       "100000",
		"pp_ResponseCode": "000",
	}
	tamperedAmt["pp_SecureHash"] = adapter.ComputeSecureHash(tamperedAmt)
	if _, err := svc.HandleCallback(context.Background(), tamperedAmt, "", ""); !errors.Is(err, ErrAmountMismatch) {
		t.Fatalf("expected ErrAmountMismatch, got %v", err)
	}

	// 3. Gateway decline code 024 -> IntentStatusFailed, 0 credits
	failed := map[string]string{
		"pp_MerchantID":      "MC_GIKI_TEST",
		"pp_TxnRefNo":        initRes.Intent.TxnRefNo,
		"pp_Amount":          "50000",
		"pp_ResponseCode":    "024",
		"pp_ResponseMessage": "Insufficient balance",
	}
	failed["pp_SecureHash"] = adapter.ComputeSecureHash(failed)
	failRes, err := svc.HandleCallback(context.Background(), failed, "", "")
	if err != nil || failRes.Status != IntentStatusFailed {
		t.Fatalf("expected IntentStatusFailed, got res=%+v err=%v", failRes, err)
	}

	if repo.creditCalls != 0 || repo.userBalance[userID] != 0 {
		t.Fatalf("expected 0 credits and 0 balance, got creditCalls=%d balance=%d", repo.creditCalls, repo.userBalance[userID])
	}
}
