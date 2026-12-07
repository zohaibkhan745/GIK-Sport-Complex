package membership

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/user"
)

type fakeMembershipService struct {
	summaryResp *UserMembershipSummary
	summaryErr  error
	purchaseFn  func(ctx context.Context, userID uuid.UUID, planType PlanType, idemKey string) (*Membership, error)
	listResp    []*Membership
	listErr     error
	planResp    *GymMembershipPlan
	planErr     error
	updateFn    func(ctx context.Context, planCode, name string, durationDays int, pricePaisa int64, description string, directorID uuid.UUID) (*GymMembershipPlan, error)
}

func (f *fakeMembershipService) PurchaseOrRenewPass(ctx context.Context, userID uuid.UUID, planType PlanType, idempotencyKey string) (*Membership, error) {
	if f.purchaseFn != nil {
		return f.purchaseFn(ctx, userID, planType, idempotencyKey)
	}
	return nil, ErrInvalidPlanType
}

func (f *fakeMembershipService) GetUserSummary(ctx context.Context, userID uuid.UUID) (*UserMembershipSummary, error) {
	if f.summaryErr != nil {
		return nil, f.summaryErr
	}
	if f.summaryResp != nil {
		return f.summaryResp, nil
	}
	return &UserMembershipSummary{History: []*Membership{}}, nil
}

func (f *fakeMembershipService) ListAllMemberships(ctx context.Context, limit, offset int) ([]*Membership, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResp, nil
}

func (f *fakeMembershipService) GetDefaultPlan(ctx context.Context) (*GymMembershipPlan, error) {
	if f.planErr != nil {
		return nil, f.planErr
	}
	return f.planResp, nil
}

func (f *fakeMembershipService) UpdatePlan(ctx context.Context, planCode string, name string, durationDays int, pricePaisa int64, description string, directorID uuid.UUID) (*GymMembershipPlan, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, planCode, name, durationDays, pricePaisa, description, directorID)
	}
	return nil, ErrPlanNotFound
}

func setupMembershipTestApp(svc ServiceAPI, principalUser *user.User) *fiber.App {
	app := fiber.New()
	api := app.Group("/api")
	h := NewHandler(svc, 2*time.Second)

	allowAll := func(c *fiber.Ctx) error { return c.Next() }
	injectAuth := func(c *fiber.Ctx) error {
		if principalUser == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		authentication.SetPrincipalForTest(c, &authentication.AuthenticatedPrincipal{User: principalUser})
		return c.Next()
	}

	h.RegisterRoutes(api, allowAll, injectAuth, allowAll)
	return app
}

func TestHandler_EmptyListsSerializeAsJSONArray(t *testing.T) {
	director := &user.User{
		ID:    uuid.New(),
		Roles: []user.Role{user.RoleSportsDirector},
	}
	svc := &fakeMembershipService{
		summaryResp: &UserMembershipSummary{IsActive: false, History: nil},
		listResp:    nil,
	}
	app := setupMembershipTestApp(svc, director)

	reqAdmin := httptest.NewRequest(http.MethodGet, "/api/admin/memberships", nil)
	respAdmin, err := app.Test(reqAdmin)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = respAdmin.Body.Close() }()

	bodyAdmin, _ := io.ReadAll(respAdmin.Body)
	if strings.TrimSpace(string(bodyAdmin)) != "[]" {
		t.Errorf("expected empty admin list to serialize as [], got %s", string(bodyAdmin))
	}
	if respAdmin.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("expected Cache-Control: no-store, got %q", respAdmin.Header.Get("Cache-Control"))
	}

	reqMe := httptest.NewRequest(http.MethodGet, "/api/memberships/me", nil)
	respMe, err := app.Test(reqMe)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = respMe.Body.Close() }()

	var sum SummaryResponse
	if err := json.NewDecoder(respMe.Body).Decode(&sum); err != nil {
		t.Fatalf("failed to decode summary: %v", err)
	}
	if sum.History == nil {
		t.Error("expected non-nil empty History slice in SummaryResponse")
	}
}

func TestHandler_PurchasePass_DynamicPlanSupport(t *testing.T) {
	student := &user.User{
		ID:    uuid.New(),
		Roles: []user.Role{user.RoleStudent},
	}
	var capturedPlan PlanType
	svc := &fakeMembershipService{
		purchaseFn: func(ctx context.Context, userID uuid.UUID, planType PlanType, idemKey string) (*Membership, error) {
			capturedPlan = planType
			if planType == "UNKNOWN_PLAN" {
				return nil, ErrInvalidPlanType
			}
			now := time.Now().UTC()
			return &Membership{
				ID:                 uuid.New(),
				UserID:             userID,
				PlanType:           planType,
				Status:             MembershipStatusActive,
				StartTime:          now,
				EndTime:            now.Add(90 * 24 * time.Hour),
				PricePaisa:         750000,
				DebitTransactionID: uuid.New(),
				IdempotencyKey:     idemKey,
				CreatedAt:          now,
			}, nil
		},
	}
	app := setupMembershipTestApp(svc, student)

	// Custom plan code should be normalized and forwarded to service
	reqCustom := httptest.NewRequest(http.MethodPost, "/api/memberships/purchase", bytes.NewBufferString(`{"planType":"semester_90_day","idempotencyKey":"k1"}`))
	reqCustom.Header.Set("Content-Type", "application/json")
	respCustom, err := app.Test(reqCustom)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = respCustom.Body.Close()
	if respCustom.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for valid custom plan, got %d", respCustom.StatusCode)
	}
	if capturedPlan != "SEMESTER_90_DAY" {
		t.Errorf("expected normalized plan SEMESTER_90_DAY, got %q", capturedPlan)
	}

	// Unknown plan returns 400 Bad Request
	reqUnknown := httptest.NewRequest(http.MethodPost, "/api/memberships/purchase", bytes.NewBufferString(`{"planType":"UNKNOWN_PLAN","idempotencyKey":"k2"}`))
	reqUnknown.Header.Set("Content-Type", "application/json")
	respUnknown, _ := app.Test(reqUnknown)
	_ = respUnknown.Body.Close()
	if respUnknown.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for unknown plan, got %d", respUnknown.StatusCode)
	}
}

func TestHandler_UpdatePlan_ValidationAndForwarding(t *testing.T) {
	director := &user.User{
		ID:    uuid.New(),
		Roles: []user.Role{user.RoleSportsDirector},
	}
	var capturedCode string
	svc := &fakeMembershipService{
		updateFn: func(ctx context.Context, planCode, name string, durationDays int, pricePaisa int64, description string, directorID uuid.UUID) (*GymMembershipPlan, error) {
			capturedCode = planCode
			return &GymMembershipPlan{
				ID:           uuid.New(),
				PlanCode:     "STANDARD_30_DAY",
				Name:         name,
				DurationDays: durationDays,
				PricePaisa:   pricePaisa,
				IsActive:     true,
				Description:  description,
			}, nil
		},
	}
	app := setupMembershipTestApp(svc, director)

	req := httptest.NewRequest(http.MethodPatch, "/api/admin/membership/plan", bytes.NewBufferString(`{"name":"Updated Gym","durationDays":30,"pricePaisa":350000,"description":"New gear"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if capturedCode != "" {
		// Service defaults blank planCode to STANDARD_30_DAY
		t.Errorf("expected empty planCode forwarded when omitted, got %q", capturedCode)
	}
}
