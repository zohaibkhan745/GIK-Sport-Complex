//go:build integration

package padel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/auth"
	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/user"
	"giki-sports-backend/internal/wallet"
)

func TestPadelHTTP_Integration(t *testing.T) {
	repo, pool, cleanup := setupPadelIntegrationTest(t)
	defer cleanup()

	ctx := context.Background()

	// 1. Initialize real authentication stack
	userRepo := user.NewRepository(pool)
	sessionRepo := session.NewRepository(pool)

	authService, err := authentication.NewService(userRepo, sessionRepo)
	if err != nil {
		t.Fatalf("failed to initialize auth service: %v", err)
	}

	authCfg := config.AuthConfig{
		CookieName:         "giki_session",
		CookieSecure:       false,
		CookiePath:         "/api",
		CookieSameSite:     "Lax",
		TrustedOrigins:     []string{"http://127.0.0.1:5173", "http://localhost:5173"},
		LoginMaxConcurrent: 4,
		RequestTimeout:     5 * time.Second,
		LoginRateLimit:     50,
		LoginRateWindow:    time.Minute,
	}

	authHandler := authentication.NewHandler(authService, authCfg)
	walletSvc := wallet.NewService(pool)
	padelUoW := NewUnitOfWork(pool, walletSvc)
	padelService := NewService(repo, walletSvc, padelUoW)
	padelHandler := NewHandler(padelService, 5*time.Second)

	app := fiber.New()
	api := app.Group("/api")

	authHandler.RegisterRoutes(api)
	padelHandler.RegisterPublicRoutes(api, authHandler.OptionalAuth())
	padelHandler.RegisterAuthenticatedRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
	)
	padelHandler.RegisterAdminRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)

	// Seed test facility: Campus Padel Court 1
	facID := uuid.MustParse("f0000000-0000-0000-0000-000000000001")
	_, err = pool.Exec(ctx, `
		INSERT INTO giki_sports.facilities (id, slug, name, status)
		VALUES ($1, 'campus-padel-court-1', 'Campus Padel Court 1', 'active');
	`, facID)
	if err != nil {
		t.Fatalf("failed to seed facility: %v", err)
	}

	// Helper to seed a user and login to obtain session cookie
	seedAndLoginUser := func(email, name string, role user.Role) (uuid.UUID, string) {
		userID := uuid.New()
		passHash, err := auth.Hash("testpassword123")
		if err != nil {
			t.Fatalf("failed to hash password: %v", err)
		}

		_, err = pool.Exec(ctx, `
			INSERT INTO giki_sports.users (id, email, display_name, password_hash)
			VALUES ($1, $2, $3, $4);
		`, userID, email, name, passHash)
		if err != nil {
			t.Fatalf("failed to seed user %s: %v", email, err)
		}

		_, err = pool.Exec(ctx, `
			INSERT INTO giki_sports.user_roles (user_id, role)
			VALUES ($1, $2);
		`, userID, role)
		if err != nil {
			t.Fatalf("failed to seed role for %s: %v", email, err)
		}

		loginPayload := fmt.Sprintf(`{"email":%q,"password":"testpassword123"}`, email)
		req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(loginPayload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5173")

		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatalf("login request failed for %s: %v", email, err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("login failed for %s (status %d): %s", email, resp.StatusCode, string(body))
		}

		var cookieStr string
		for _, c := range resp.Cookies() {
			if c.Name == "giki_session" {
				cookieStr = fmt.Sprintf("giki_session=%s", c.Value)
				break
			}
		}
		if cookieStr == "" {
			t.Fatalf("missing giki_session cookie in login response for %s", email)
		}

		return userID, cookieStr
	}

	studentUserID, studentCookie := seedAndLoginUser("student@example.test", "Alice Student", user.RoleStudent)
	_, directorCookie := seedAndLoginUser("director@example.test", "Director Sports", user.RoleSportsDirector)

	t.Run("public can list padel facilities", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/padel/facilities", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var facs []FacilitySummaryDTO
		_ = json.NewDecoder(resp.Body).Decode(&facs)
		if len(facs) == 0 {
			t.Fatalf("expected at least 1 facility, got %d", len(facs))
		}
		if facs[0].ID != facID.String() {
			t.Errorf("expected facility ID %s, got %s", facID, facs[0].ID)
		}
	})

	t.Run("unauthenticated user cannot call generate slots (401 Unauthorized)", func(t *testing.T) {
		body, _ := json.Marshal(GenerateSlotsRequest{
			FacilityID: facID.String(),
			Date:       "2026-11-20",
		})
		req := httptest.NewRequest("POST", "/api/admin/padel/slots/generate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5173")

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected 401 Unauthorized, got %d", resp.StatusCode)
		}
	})

	t.Run("student cannot call generate slots (403 Forbidden)", func(t *testing.T) {
		body, _ := json.Marshal(GenerateSlotsRequest{
			FacilityID: facID.String(),
			Date:       "2026-11-20",
		})
		req := httptest.NewRequest("POST", "/api/admin/padel/slots/generate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", studentCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden, got %d", resp.StatusCode)
		}
	})

	t.Run("sports director without trusted origin is rejected (403 Forbidden)", func(t *testing.T) {
		body, _ := json.Marshal(GenerateSlotsRequest{
			FacilityID: facID.String(),
			Date:       "2026-11-20",
		})
		req := httptest.NewRequest("POST", "/api/admin/padel/slots/generate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://evil-attacker.example")
		req.Header.Set("Cookie", directorCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden for untrusted origin, got %d", resp.StatusCode)
		}
	})

	var createdSlotID string
	t.Run("sports director with trusted origin generates slots successfully (201 Created)", func(t *testing.T) {
		body, _ := json.Marshal(GenerateSlotsRequest{
			FacilityID:          facID.String(),
			Date:                "2026-11-20",
			StartHour:           8,
			EndHour:             23,
			SlotDurationMinutes: 60,
			PricePaisa:          "150000",
		})
		req := httptest.NewRequest("POST", "/api/admin/padel/slots/generate", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", directorCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusCreated {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 201 Created, got %d: %s", resp.StatusCode, string(b))
		}

		var genResp GenerateSlotsResponse
		_ = json.NewDecoder(resp.Body).Decode(&genResp)
		if genResp.SlotsCreated != 15 {
			t.Fatalf("expected 15 slots created, got %d", genResp.SlotsCreated)
		}
		if len(genResp.Slots) != 15 {
			t.Fatalf("expected 15 slots returned, got %d", len(genResp.Slots))
		}
		createdSlotID = genResp.Slots[0].ID
	})

	t.Run("public GET /api/padel/slots?date=2026-11-20 returns generated slots with exact paisa strings", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/padel/slots?date=2026-11-20", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
		}

		var slotsResp SlotsResponse
		_ = json.NewDecoder(resp.Body).Decode(&slotsResp)
		if len(slotsResp.Slots) != 15 {
			t.Fatalf("expected 15 slots, got %d", len(slotsResp.Slots))
		}
		firstSlot := slotsResp.Slots[0]
		if firstSlot.PricePaisa != "150000" {
			t.Errorf("expected pricePaisa string '150000', got %q", firstSlot.PricePaisa)
		}
		if firstSlot.Status != "AVAILABLE" {
			t.Errorf("expected status 'AVAILABLE', got %q", firstSlot.Status)
		}
	})

	t.Run("sports director can update slot price via PATCH /api/admin/padel/slots/:id", func(t *testing.T) {
		newPrice := "180000"
		body, _ := json.Marshal(UpdateSlotRequest{
			PricePaisa: &newPrice,
		})
		req := httptest.NewRequest("PATCH", "/api/admin/padel/slots/"+createdSlotID, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", directorCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(b))
		}

		var updated SlotDTO
		_ = json.NewDecoder(resp.Body).Decode(&updated)
		if updated.PricePaisa != "180000" {
			t.Errorf("expected updated pricePaisa '180000', got %q", updated.PricePaisa)
		}
	})

	// --- Step 12D Hold State Machine Verification ---
	t.Run("unauthenticated POST /api/padel/slots/:id/hold returns 401 Unauthorized", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/hold", nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected 401 Unauthorized, got %d", resp.StatusCode)
		}
	})

	t.Run("untrusted origin for hold returns 403 Forbidden", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/hold", nil)
		req.Header.Set("Origin", "http://malicious-site.example")
		req.Header.Set("Cookie", studentCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden for untrusted origin, got %d", resp.StatusCode)
		}
	})

	t.Run("Student Alice successfully acquires 5-minute hold on available slot (200 OK)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/hold", nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", studentCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(b))
		}

		var holdResp HoldSlotResponse
		_ = json.NewDecoder(resp.Body).Decode(&holdResp)
		if holdResp.Status != "HELD" {
			t.Errorf("expected status HELD, got %s", holdResp.Status)
		}
		if holdResp.RemainingSeconds <= 0 || holdResp.RemainingSeconds > 300 {
			t.Errorf("expected remainingSeconds between 1 and 300, got %d", holdResp.RemainingSeconds)
		}
		if holdResp.PricePaisa != "180000" {
			t.Errorf("expected pricePaisa '180000', got %q", holdResp.PricePaisa)
		}
	})

	t.Run("Another student Bob attempting to hold Alice's active slot receives 409 Conflict", func(t *testing.T) {
		_, bobCookie := seedAndLoginUser("bob@example.test", "Bob Student", user.RoleStudent)

		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/hold", nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", bobCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusConflict {
			t.Errorf("expected 409 Conflict, got %d", resp.StatusCode)
		}

		var errResp ErrorResponse
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		if errResp.Error != "slot is currently held by another user" {
			t.Errorf("expected error 'slot is currently held by another user', got %q", errResp.Error)
		}
	})

	t.Run("Bob cannot release Alice's hold (403 Forbidden)", func(t *testing.T) {
		_, bobCookie := seedAndLoginUser("bob-releaser@example.test", "Bob Releaser", user.RoleStudent)

		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/release-hold", nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", bobCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden, got %d", resp.StatusCode)
		}
	})

	t.Run("Alice voluntarily releases her hold (200 OK)", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/release-hold", nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		req.Header.Set("Cookie", studentCookie)

		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(b))
		}

		var relResp ReleaseHoldResponse
		_ = json.NewDecoder(resp.Body).Decode(&relResp)
		if relResp.Status != "AVAILABLE" {
			t.Errorf("expected status AVAILABLE, got %s", relResp.Status)
		}
	})

	t.Run("Full HTTP Checkout Flow with Wallet Debit and Replay (POST /api/padel/checkout)", func(t *testing.T) {
		// 1. Re-acquire hold for Alice
		reqHold := httptest.NewRequest("POST", "/api/padel/slots/"+createdSlotID+"/hold", nil)
		reqHold.Header.Set("Origin", "http://127.0.0.1:5173")
		reqHold.Header.Set("Cookie", studentCookie)
		respHold, err := app.Test(reqHold)
		if err != nil {
			t.Fatalf("unexpected hold error: %v", err)
		}
		if respHold.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK on hold, got %d", respHold.StatusCode)
		}

		// 2. Checkout without funds returns 400 Bad Request
		checkoutPayload, _ := json.Marshal(CheckoutRequest{
			SlotID:         createdSlotID,
			IdempotencyKey: "http-checkout-alice-key",
		})
		reqCheckoutNoFunds := httptest.NewRequest("POST", "/api/padel/checkout", bytes.NewReader(checkoutPayload))
		reqCheckoutNoFunds.Header.Set("Origin", "http://127.0.0.1:5173")
		reqCheckoutNoFunds.Header.Set("Content-Type", "application/json")
		reqCheckoutNoFunds.Header.Set("Cookie", studentCookie)
		respNoFunds, err := app.Test(reqCheckoutNoFunds)
		if err != nil {
			t.Fatalf("unexpected checkout error: %v", err)
		}
		if respNoFunds.StatusCode != http.StatusBadRequest {
			t.Errorf("expected 400 Bad Request due to insufficient funds, got %d", respNoFunds.StatusCode)
		}

		// 3. Fund Alice's wallet
		aliceWallet, err := walletSvc.CreateWallet(ctx, &studentUserID, "Alice Personal", wallet.WalletTypePersonal, "PKR")
		if err != nil {
			t.Fatalf("failed to create wallet for Alice: %v", err)
		}
		clearingWallet, err := walletSvc.CreateWallet(ctx, nil, "Clearing HTTP", wallet.WalletTypeLiability, "PKR")
		if err != nil {
			t.Fatalf("failed to create clearing wallet: %v", err)
		}
		_, err = walletSvc.PostTransaction(ctx, wallet.TransferParams{
			SenderWalletID:   clearingWallet.ID,
			ReceiverWalletID: aliceWallet.ID,
			Amount:           500000,
			Type:             "TOPUP",
			ReferenceID:      "TOPUP-HTTP-ALICE",
			Description:      "HTTP topup",
		})
		if err != nil {
			t.Fatalf("failed to fund Alice: %v", err)
		}

		// 4. Successful Checkout with funds
		reqCheckoutSuccess := httptest.NewRequest("POST", "/api/padel/checkout", bytes.NewReader(checkoutPayload))
		reqCheckoutSuccess.Header.Set("Origin", "http://127.0.0.1:5173")
		reqCheckoutSuccess.Header.Set("Content-Type", "application/json")
		reqCheckoutSuccess.Header.Set("Cookie", studentCookie)
		respSuccess, err := app.Test(reqCheckoutSuccess)
		if err != nil {
			t.Fatalf("unexpected checkout error: %v", err)
		}
		if respSuccess.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(respSuccess.Body)
			t.Fatalf("expected 200 OK on checkout, got %d: %s", respSuccess.StatusCode, string(b))
		}

		var confirm BookingConfirmationDTO
		if err := json.NewDecoder(respSuccess.Body).Decode(&confirm); err != nil {
			t.Fatalf("failed to decode confirmation DTO: %v", err)
		}
		if confirm.AlreadyBooked {
			t.Errorf("expected AlreadyBooked to be false on initial checkout")
		}
		if len(confirm.CheckInCode) != 4 {
			t.Errorf("expected 4-digit check-in code, got %s", confirm.CheckInCode)
		}

		// 5. Replay with identical key returns 200 OK with AlreadyBooked: true
		reqReplay := httptest.NewRequest("POST", "/api/padel/checkout", bytes.NewReader(checkoutPayload))
		reqReplay.Header.Set("Origin", "http://127.0.0.1:5173")
		reqReplay.Header.Set("Content-Type", "application/json")
		reqReplay.Header.Set("Cookie", studentCookie)
		respReplay, err := app.Test(reqReplay)
		if err != nil {
			t.Fatalf("unexpected replay error: %v", err)
		}
		if respReplay.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK on replay, got %d", respReplay.StatusCode)
		}

		var replayConfirm BookingConfirmationDTO
		if err := json.NewDecoder(respReplay.Body).Decode(&replayConfirm); err != nil {
			t.Fatalf("failed to decode replay DTO: %v", err)
		}
		if !replayConfirm.AlreadyBooked {
			t.Errorf("expected AlreadyBooked to be true on replay")
		}
		if replayConfirm.BookingID != confirm.BookingID {
			t.Errorf("expected matching BookingID %s, got %s", confirm.BookingID, replayConfirm.BookingID)
		}
	})

	t.Run("OptionalAuth populates isHeldByMe accurately and facility status blocks HoldSlot/Checkout (QR-05)", func(t *testing.T) {
		// Fetch slots for 2026-11-20 to pick a fresh AVAILABLE slot
		reqSlots := httptest.NewRequest("GET", "/api/padel/slots?date=2026-11-20&facilityId="+facID.String(), nil)
		respSlots, err := app.Test(reqSlots)
		if err != nil {
			t.Fatalf("failed to list slots: %v", err)
		}
		var slotsResp SlotsResponse
		_ = json.NewDecoder(respSlots.Body).Decode(&slotsResp)
		respSlots.Body.Close()

		var freshSlotID string
		for _, s := range slotsResp.Slots {
			if s.Status == "AVAILABLE" {
				freshSlotID = s.ID
				break
			}
		}
		if freshSlotID == "" {
			t.Fatal("expected at least one AVAILABLE slot")
		}

		// 1. Alice holds freshSlotID
		reqHold := httptest.NewRequest("POST", "/api/padel/slots/"+freshSlotID+"/hold", nil)
		reqHold.Header.Set("Origin", "http://127.0.0.1:5173")
		reqHold.Header.Set("Cookie", studentCookie)
		respHold, err := app.Test(reqHold)
		if err != nil {
			t.Fatalf("hold failed: %v", err)
		}
		respHold.Body.Close()
		if respHold.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK holding fresh slot, got %d", respHold.StatusCode)
		}

		// 2. GET /api/padel/slots WITH Alice's cookie -> isHeldByMe == true
		reqSlotsAlice := httptest.NewRequest("GET", "/api/padel/slots?date=2026-11-20&facilityId="+facID.String(), nil)
		reqSlotsAlice.AddCookie(&http.Cookie{Name: "giki_session", Value: strings.TrimPrefix(strings.Split(studentCookie, ";")[0], "giki_session=")})
		respSlotsAlice, err := app.Test(reqSlotsAlice)
		if err != nil {
			t.Fatalf("get slots as Alice failed: %v", err)
		}
		var aliceSlots SlotsResponse
		_ = json.NewDecoder(respSlotsAlice.Body).Decode(&aliceSlots)
		respSlotsAlice.Body.Close()

		foundHeldByMe := false
		for _, s := range aliceSlots.Slots {
			if s.ID == freshSlotID {
				foundHeldByMe = s.IsHeldByMe
			}
		}
		if !foundHeldByMe {
			t.Errorf("expected isHeldByMe=true for Alice on slot %s", freshSlotID)
		}

		// 3. GET /api/padel/slots anonymously -> isHeldByMe == false
		reqSlotsAnon := httptest.NewRequest("GET", "/api/padel/slots?date=2026-11-20&facilityId="+facID.String(), nil)
		respSlotsAnon, _ := app.Test(reqSlotsAnon)
		var anonSlots SlotsResponse
		_ = json.NewDecoder(respSlotsAnon.Body).Decode(&anonSlots)
		respSlotsAnon.Body.Close()
		for _, s := range anonSlots.Slots {
			if s.ID == freshSlotID && s.IsHeldByMe {
				t.Errorf("expected isHeldByMe=false for anonymous caller on slot %s", freshSlotID)
			}
		}

		// 4. Mark facility under maintenance -> Checkout on Alice's existing hold must be rejected (409) with 0 wallet debit
		balBefore, err := walletSvc.GetUserWalletBalance(ctx, studentUserID)
		if err != nil {
			t.Fatalf("failed to check Alice balance: %v", err)
		}

		_, err = pool.Exec(ctx, `
			UPDATE giki_sports.facilities
			SET status = 'maintenance', status_until = now() + INTERVAL '2 hours'
			WHERE id = $1;
		`, facID)
		if err != nil {
			t.Fatalf("failed to set facility maintenance: %v", err)
		}

		stalePayload, _ := json.Marshal(CheckoutRequest{
			SlotID:         freshSlotID,
			IdempotencyKey: "stale-closure-checkout-key",
		})
		reqStaleCheckout := httptest.NewRequest("POST", "/api/padel/checkout", bytes.NewReader(stalePayload))
		reqStaleCheckout.Header.Set("Origin", "http://127.0.0.1:5173")
		reqStaleCheckout.Header.Set("Content-Type", "application/json")
		reqStaleCheckout.Header.Set("Cookie", studentCookie)
		respStale, err := app.Test(reqStaleCheckout)
		if err != nil {
			t.Fatalf("stale checkout request error: %v", err)
		}
		respStale.Body.Close()
		if respStale.StatusCode != http.StatusConflict {
			t.Errorf("expected 409 Conflict for checkout during facility maintenance, got %d", respStale.StatusCode)
		}

		balAfter, err := walletSvc.GetUserWalletBalance(ctx, studentUserID)
		if err != nil {
			t.Fatalf("failed to check Alice balance after rejected checkout: %v", err)
		}
		if balAfter.Balance != balBefore.Balance {
			t.Errorf("expected zero wallet debit on rejected checkout: before=%d, after=%d", balBefore.Balance, balAfter.Balance)
		}

		// 5. Attempting a new HoldSlot during maintenance also returns 409 Conflict
		var anotherSlotID string
		for _, s := range slotsResp.Slots {
			if s.Status == "AVAILABLE" && s.ID != freshSlotID {
				anotherSlotID = s.ID
				break
			}
		}
		reqHoldMaint := httptest.NewRequest("POST", "/api/padel/slots/"+anotherSlotID+"/hold", nil)
		reqHoldMaint.Header.Set("Origin", "http://127.0.0.1:5173")
		reqHoldMaint.Header.Set("Cookie", studentCookie)
		respHoldMaint, _ := app.Test(reqHoldMaint)
		respHoldMaint.Body.Close()
		if respHoldMaint.StatusCode != http.StatusConflict {
			t.Errorf("expected 409 Conflict for HoldSlot during facility maintenance, got %d", respHoldMaint.StatusCode)
		}

		// 6. Elapsed status_until auto-reverts to active, allowing HoldSlot and Checkout
		_, err = pool.Exec(ctx, `
			UPDATE giki_sports.facilities
			SET status_until = now() - INTERVAL '1 minute'
			WHERE id = $1;
		`, facID)
		if err != nil {
			t.Fatalf("failed to expire status_until: %v", err)
		}

		reqCheckoutReverted := httptest.NewRequest("POST", "/api/padel/checkout", bytes.NewReader(stalePayload))
		reqCheckoutReverted.Header.Set("Origin", "http://127.0.0.1:5173")
		reqCheckoutReverted.Header.Set("Content-Type", "application/json")
		reqCheckoutReverted.Header.Set("Cookie", studentCookie)
		respReverted, err := app.Test(reqCheckoutReverted)
		if err != nil {
			t.Fatalf("checkout after status_until expiry failed: %v", err)
		}
		respReverted.Body.Close()
		if respReverted.StatusCode != http.StatusOK {
			t.Errorf("expected 200 OK after maintenance status_until elapsed, got %d", respReverted.StatusCode)
		}

		// 7. Verify GET /api/padel/bookings/me returns Alice's bookings with checkInCode, and Bob sees []
		reqMyBookings := httptest.NewRequest("GET", "/api/padel/bookings/me", nil)
		reqMyBookings.Header.Set("Cookie", studentCookie)
		respMyBookings, err := app.Test(reqMyBookings)
		if err != nil {
			t.Fatalf("GET /api/padel/bookings/me failed: %v", err)
		}
		if respMyBookings.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK on /bookings/me, got %d", respMyBookings.StatusCode)
		}
		var aliceBookings []UserBookingDTO
		_ = json.NewDecoder(respMyBookings.Body).Decode(&aliceBookings)
		respMyBookings.Body.Close()
		if len(aliceBookings) != 2 {
			t.Errorf("expected 2 bookings for Alice, got %d", len(aliceBookings))
		}
		for _, b := range aliceBookings {
			if len(b.CheckInCode) != 4 {
				t.Errorf("expected 4-digit checkInCode on user booking, got %q", b.CheckInCode)
			}
		}

		// Bob (different user) sees 0 bookings and cannot access admin endpoint
		_, otherCookie := seedAndLoginUser("bob-viewer@example.test", "Bob Viewer", user.RoleStudent)
		reqBobBookings := httptest.NewRequest("GET", "/api/padel/bookings/me", nil)
		reqBobBookings.Header.Set("Cookie", otherCookie)
		respBobBookings, _ := app.Test(reqBobBookings)
		var bobBookings []UserBookingDTO
		_ = json.NewDecoder(respBobBookings.Body).Decode(&bobBookings)
		respBobBookings.Body.Close()
		if len(bobBookings) != 0 {
			t.Errorf("expected 0 bookings for Bob (owner isolation QR-02), got %d", len(bobBookings))
		}

		reqStudentAdmin := httptest.NewRequest("GET", "/api/admin/padel/bookings", nil)
		reqStudentAdmin.Header.Set("Cookie", otherCookie)
		respStudentAdmin, _ := app.Test(reqStudentAdmin)
		respStudentAdmin.Body.Close()
		if respStudentAdmin.StatusCode != http.StatusForbidden {
			t.Errorf("expected 403 Forbidden for student on /api/admin/padel/bookings, got %d", respStudentAdmin.StatusCode)
		}

		reqDirAdmin := httptest.NewRequest("GET", "/api/admin/padel/bookings?status=CONFIRMED&date=2026-11-20", nil)
		reqDirAdmin.Header.Set("Cookie", directorCookie)
		respDirAdmin, err := app.Test(reqDirAdmin)
		if err != nil {
			t.Fatalf("GET /api/admin/padel/bookings failed: %v", err)
		}
		if respDirAdmin.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK for director on /api/admin/padel/bookings, got %d", respDirAdmin.StatusCode)
		}
		var adminBookings []AdminBookingDTO
		_ = json.NewDecoder(respDirAdmin.Body).Decode(&adminBookings)
		respDirAdmin.Body.Close()
		if len(adminBookings) != 2 {
			t.Errorf("expected 2 CONFIRMED bookings in admin list, got %d", len(adminBookings))
		}
	})
}
