package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/user"
)

type fakePaymentService struct {
	initiateFn func(ctx context.Context, userID uuid.UUID, amountPaisa int64, description string) (*InitiateTopUpResult, error)
	listFn     func(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error)
	callbackFn func(ctx context.Context, payload map[string]string, ipAddress, userAgent string) (*CallbackProcessResult, error)
}

func (f *fakePaymentService) InitiateTopUp(ctx context.Context, userID uuid.UUID, amountPaisa int64, description string) (*InitiateTopUpResult, error) {
	if f.initiateFn != nil {
		return f.initiateFn(ctx, userID, amountPaisa, description)
	}
	return nil, errors.New("not configured")
}

func (f *fakePaymentService) ListMyIntents(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID)
	}
	return []TopUpIntent{}, nil
}

func (f *fakePaymentService) HandleCallback(ctx context.Context, payload map[string]string, ipAddress, userAgent string) (*CallbackProcessResult, error) {
	if f.callbackFn != nil {
		return f.callbackFn(ctx, payload, ipAddress, userAgent)
	}
	return nil, errors.New("not configured")
}

func newPaymentTestApp(svc paymentService, principalUser *user.User) *fiber.App {
	app := fiber.New()
	if principalUser != nil {
		app.Use(func(c *fiber.Ctx) error {
			authentication.SetPrincipalForTest(c, &authentication.AuthenticatedPrincipal{
				User:    principalUser,
				Session: &session.Session{ID: uuid.New(), UserID: principalUser.ID},
			})
			return c.Next()
		})
	}
	passOrigin := func(c *fiber.Ctx) error { return c.Next() }
	requireAuth := func(c *fiber.Ctx) error {
		if _, ok := authentication.GetPrincipal(c); !ok {
			return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized"})
		}
		return c.Next()
	}

	h := NewHandler(svc, 2*time.Second)
	api := app.Group("/api")
	h.RegisterProtectedRoutes(api, passOrigin, requireAuth)
	h.RegisterCallbackRoutes(api)
	return app
}

func TestHandler_InitiateAndListIntents(t *testing.T) {
	u := &user.User{ID: uuid.New(), Email: "student@giki.edu.pk", Roles: []user.Role{user.RoleStudent}}
	intentID := uuid.New()

	svc := &fakePaymentService{
		initiateFn: func(ctx context.Context, userID uuid.UUID, amountPaisa int64, description string) (*InitiateTopUpResult, error) {
			return &InitiateTopUpResult{
				Intent: &TopUpIntent{
					ID:          intentID,
					UserID:      userID,
					Provider:    "jazzcash",
					TxnRefNo:    "T260402150000ABC123",
					AmountPaisa: amountPaisa,
					Currency:    "PKR",
					Status:      IntentStatusPending,
				},
				Checkout: &InitiateResponse{
					Provider:  "jazzcash",
					TxnRefNo:  "T260402150000ABC123",
					ActionURL: "https://sandbox.jazzcash.com.pk/CustomerPortal/transactionmanagement/merchantform",
					Method:    http.MethodPost,
					Fields:    map[string]string{"pp_TxnRefNo": "T260402150000ABC123"},
				},
			}, nil
		},
		listFn: func(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error) {
			return []TopUpIntent{}, nil
		},
	}

	app := newPaymentTestApp(svc, u)

	t.Run("initiate topup succeeds with 201", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/payments/topup/initiate", bytes.NewBufferString(`{"amountPaisa":50000}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 2000)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d", resp.StatusCode)
		}
		var out InitiateTopUpHTTPResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if out.AmountPaisa != "50000" || out.Status != "PENDING" {
			t.Errorf("unexpected response: %+v", out)
		}
	})

	t.Run("unknown fields rejected with 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/payments/topup/initiate", bytes.NewBufferString(`{"amountPaisa":50000,"userId":"spoof"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, 2000)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on unknown field, got %d", resp.StatusCode)
		}
	})

	t.Run("list empty intents serializes []", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/payments/topup/me", nil)
		resp, _ := app.Test(req, 2000)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var out TopUpHistoryResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if out.Intents == nil || len(out.Intents) != 0 {
			t.Fatalf("expected non-nil empty intents slice, got %#v", out.Intents)
		}
	})

	t.Run("unauthenticated requests return 401", func(t *testing.T) {
		unauthApp := newPaymentTestApp(svc, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/payments/topup/me", nil)
		resp, _ := unauthApp.Test(req, 2000)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
}

func TestHandler_JazzCashCallback(t *testing.T) {
	txID := uuid.New()
	intentID := uuid.New()

	t.Run("accepts form-urlencoded callback", func(t *testing.T) {
		svc := &fakePaymentService{
			callbackFn: func(ctx context.Context, payload map[string]string, ip, ua string) (*CallbackProcessResult, error) {
				if payload["pp_TxnRefNo"] != "T260402150000ABC123" {
					t.Errorf("unexpected txn ref: %q", payload["pp_TxnRefNo"])
				}
				return &CallbackProcessResult{
					IntentID:            intentID,
					TxnRefNo:            "T260402150000ABC123",
					Status:              IntentStatusSucceeded,
					WalletTransactionID: &txID,
					AmountPaisa:         50000,
					AlreadyCredited:     false,
				}, nil
			},
		}
		app := newPaymentTestApp(svc, nil)
		form := url.Values{}
		form.Set("pp_TxnRefNo", "T260402150000ABC123")
		form.Set("pp_ResponseCode", "000")
		form.Set("pp_SecureHash", "ABC")

		req := httptest.NewRequest(http.MethodPost, "/api/payments/jazzcash/callback", bytes.NewBufferString(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, _ := app.Test(req, 2000)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	})

	t.Run("maps signature failure to 401 and amount mismatch to 409", func(t *testing.T) {
		for _, tc := range []struct {
			err        error
			wantStatus int
		}{
			{ErrInvalidSignature, http.StatusUnauthorized},
			{ErrMerchantMismatch, http.StatusUnauthorized},
			{ErrInvalidCallbackPayload, http.StatusBadRequest},
			{ErrIntentNotFound, http.StatusNotFound},
			{ErrAmountMismatch, http.StatusConflict},
			{context.DeadlineExceeded, http.StatusServiceUnavailable},
		} {
			svc := &fakePaymentService{
				callbackFn: func(ctx context.Context, payload map[string]string, ip, ua string) (*CallbackProcessResult, error) {
					return nil, tc.err
				},
			}
			app := newPaymentTestApp(svc, nil)
			req := httptest.NewRequest(http.MethodPost, "/api/payments/jazzcash/callback", bytes.NewBufferString(`{"pp_TxnRefNo":"T1"}`))
			req.Header.Set("Content-Type", "application/json")
			resp, _ := app.Test(req, 2000)
			resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("err %v mapped to %d, want %d", tc.err, resp.StatusCode, tc.wantStatus)
			}
		}
	})
}
