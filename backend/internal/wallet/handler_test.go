package wallet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/user"
)

type fakeWalletService struct {
	getBalanceFn  func(ctx context.Context, userID uuid.UUID) (*UserWalletBalance, error)
	getHistoryFn  func(ctx context.Context, userID uuid.UUID) ([]WalletActivityItem, error)
	cashierTopUpFn func(ctx context.Context, params CashierTopUpParams) (*CashierTopUpResult, error)
}

func (f *fakeWalletService) GetUserWalletBalance(ctx context.Context, userID uuid.UUID) (*UserWalletBalance, error) {
	if f.getBalanceFn != nil {
		return f.getBalanceFn(ctx, userID)
	}
	return nil, ErrWalletNotFound
}

func (f *fakeWalletService) GetUserWalletHistory(ctx context.Context, userID uuid.UUID) ([]WalletActivityItem, error) {
	if f.getHistoryFn != nil {
		return f.getHistoryFn(ctx, userID)
	}
	return nil, nil
}

func (f *fakeWalletService) CashierTopUp(ctx context.Context, params CashierTopUpParams) (*CashierTopUpResult, error) {
	if f.cashierTopUpFn != nil {
		return f.cashierTopUpFn(ctx, params)
	}
	return nil, errors.New("not configured")
}

func newCashierTestApp(svc walletService, principalUser *user.User) *fiber.App {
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
	h.RegisterRoutes(api, requireAuth)
	h.RegisterCashierRoutes(api, passOrigin, requireAuth, authentication.RequireAnyRole(user.RoleCashier))
	return app
}

func TestHandler_CashierTopUp(t *testing.T) {
	cashier := &user.User{ID: uuid.New(), Email: "cashier@giki.edu.pk", Roles: []user.Role{user.RoleCashier}}
	targetUserID := uuid.New()
	walletID := uuid.New()
	txID := uuid.New()

	t.Run("happy path returns 201 and strict decimal paisa strings", func(t *testing.T) {
		var captured CashierTopUpParams
		svc := &fakeWalletService{
			cashierTopUpFn: func(ctx context.Context, params CashierTopUpParams) (*CashierTopUpResult, error) {
				captured = params
				return &CashierTopUpResult{
					TransactionID: txID,
					WalletID:      walletID,
					TargetUserID:  params.TargetUserID,
					AmountPaisa:   params.AmountPaisa,
					Currency:      "PKR",
					BalancePaisa:  250000,
					ReceiptRef:    "REC-2026-001",
					AlreadyPosted: false,
				}, nil
			},
		}

		app := newCashierTestApp(svc, cashier)
		body := `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":150000,"receiptRef":"REC-2026-001"}`
		req := httptest.NewRequest(http.MethodPost, "/api/wallet/top-up/cash", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 2000)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d", resp.StatusCode)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("expected Cache-Control no-store, got %q", resp.Header.Get("Cache-Control"))
		}
		if captured.CashierID != cashier.ID || captured.TargetUserID != targetUserID || captured.AmountPaisa != 150000 {
			t.Errorf("unexpected params passed to service: %+v", captured)
		}

		var out CashTopUpResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode response failed: %v", err)
		}
		if out.AmountPaisa != "150000" || out.BalancePaisa != "250000" || out.AlreadyPosted {
			t.Errorf("unexpected JSON payload: %+v", out)
		}
	})

	t.Run("idempotent replay returns 200 with alreadyPosted true", func(t *testing.T) {
		svc := &fakeWalletService{
			cashierTopUpFn: func(ctx context.Context, params CashierTopUpParams) (*CashierTopUpResult, error) {
				return &CashierTopUpResult{
					TransactionID: txID,
					WalletID:      walletID,
					TargetUserID:  params.TargetUserID,
					AmountPaisa:   params.AmountPaisa,
					Currency:      "PKR",
					BalancePaisa:  250000,
					ReceiptRef:    "REC-2026-001",
					AlreadyPosted: true,
				}, nil
			},
		}
		app := newCashierTestApp(svc, cashier)
		body := `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":150000,"receiptRef":"REC-2026-001"}`
		req := httptest.NewRequest(http.MethodPost, "/api/wallet/top-up/cash", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, 2000)
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on replay, got %d", resp.StatusCode)
		}
	})

	t.Run("non-cashier roles including super_admin are rejected with 403", func(t *testing.T) {
		svc := &fakeWalletService{}
		for _, r := range []user.Role{user.RoleStudent, user.RoleFaculty, user.RoleSportsDirector, user.RoleSuperAdmin} {
			app := newCashierTestApp(svc, &user.User{ID: uuid.New(), Roles: []user.Role{r}})
			body := `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":5000,"receiptRef":"REC-1"}`
			req := httptest.NewRequest(http.MethodPost, "/api/wallet/top-up/cash", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			resp, _ := app.Test(req, 2000)
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("role %s should receive 403 on cashier endpoint, got %d", r, resp.StatusCode)
			}
		}
	})

	t.Run("validation and error mappings", func(t *testing.T) {
		cases := []struct {
			name       string
			contentTyp string
			body       string
			svcErr     error
			wantStatus int
		}{
			{
				name:       "wrong content type",
				contentTyp: "text/plain",
				body:       `{}`,
				wantStatus: http.StatusUnsupportedMediaType,
			},
			{
				name:       "unknown JSON field rejected",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":100,"receiptRef":"R1","extra":true}`,
				wantStatus: http.StatusBadRequest,
			},
			{
				name:       "invalid targetUserId UUID",
				contentTyp: "application/json",
				body:       `{"targetUserId":"not-a-uuid","amountPaisa":100,"receiptRef":"R1"}`,
				wantStatus: http.StatusBadRequest,
			},
			{
				name:       "non-positive amountPaisa",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":0,"receiptRef":"R1"}`,
				wantStatus: http.StatusBadRequest,
			},
			{
				name:       "target user missing maps to 404",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":1000,"receiptRef":"R1"}`,
				svcErr:     ErrTargetUserNotFound,
				wantStatus: http.StatusNotFound,
			},
			{
				name:       "receipt conflict maps to 409",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":1000,"receiptRef":"R1"}`,
				svcErr:     ErrTransactionConflict,
				wantStatus: http.StatusConflict,
			},
			{
				name:       "timeout maps to 503",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":1000,"receiptRef":"R1"}`,
				svcErr:     context.DeadlineExceeded,
				wantStatus: http.StatusServiceUnavailable,
			},
			{
				name:       "unexpected failure maps to sanitized 500",
				contentTyp: "application/json",
				body:       `{"targetUserId":"` + targetUserID.String() + `","amountPaisa":1000,"receiptRef":"R1"}`,
				svcErr:     errors.New("pgx secret error"),
				wantStatus: http.StatusInternalServerError,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc := &fakeWalletService{
					cashierTopUpFn: func(ctx context.Context, params CashierTopUpParams) (*CashierTopUpResult, error) {
						return nil, tc.svcErr
					},
				}
				app := newCashierTestApp(svc, cashier)
				req := httptest.NewRequest(http.MethodPost, "/api/wallet/top-up/cash", bytes.NewBufferString(tc.body))
				if tc.contentTyp != "" {
					req.Header.Set("Content-Type", tc.contentTyp)
				}
				resp, _ := app.Test(req, 2000)
				defer resp.Body.Close()
				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("expected %d, got %d", tc.wantStatus, resp.StatusCode)
				}
			})
		}
	})
}
