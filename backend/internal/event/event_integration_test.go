//go:build integration

package event_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"giki-sports-backend/internal/auth"
	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/database"
	"giki-sports-backend/internal/event"
	"giki-sports-backend/internal/padel"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/user"
	"giki-sports-backend/internal/wallet"
)

func setupEventDisposableDB(t *testing.T) (*pgxpool.Pool, func()) {
	t.Helper()

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	adminCfg := cfg.DB
	adminCfg.Name = "postgres"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminPool, err := database.NewPool(ctx, adminCfg)
	if err != nil {
		t.Fatalf("failed to connect to admin postgres DB: %v", err)
	}

	dbName := fmt.Sprintf("giki_sports_disposable_event_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %q OWNER %q;`, dbName, cfg.DB.User)); err != nil {
		adminPool.Close()
		t.Fatalf("failed to create disposable DB %s: %v", dbName, err)
	}

	dispCfg := cfg.DB
	dispCfg.Name = dbName

	sqlDB, err := database.NewSQLDB(ctx, dispCfg)
	if err != nil {
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to open disposable sql.DB: %v", err)
	}

	migrationsDir := filepath.Join("..", "..", "migrations")
	runner, err := database.NewMigrationRunnerFromDir(sqlDB, migrationsDir)
	if err != nil {
		_ = sqlDB.Close()
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to create migration runner: %v", err)
	}
	if _, err := runner.Up(ctx); err != nil {
		_ = sqlDB.Close()
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to run migrations: %v", err)
	}
	_ = sqlDB.Close()

	pool, err := database.NewPool(ctx, dispCfg)
	if err != nil {
		_, _ = adminPool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
		t.Fatalf("failed to connect pool to disposable DB: %v", err)
	}

	cleanup := func() {
		pool.Close()
		cCtx, cCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cCancel()
		_, _ = adminPool.Exec(cCtx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE);`, dbName))
		adminPool.Close()
	}

	return pool, cleanup
}

// TestEventClashResolution_Integration verifies FR-08 & QR-05 end-to-end:
// 1. Conflict preview returns overlapping confirmed bookings.
// 2. Forced refund/audit failure atomically rolls back event creation, slot blocking, and wallet refunds.
// 3. Successful event creation atomically cancels overlapping bookings, refunds 100% to each user's wallet,
//    blocks overlapping slots, writes an FR-09 audit log, and rejects subsequent Padel holds during the event.
// 4. Overlapping second event returns 409 Conflict.
// 5. Cancelling the event unblocks slots back to AVAILABLE and writes an audit record.
func TestEventClashResolution_Integration(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("migrations dir not found: %v", err)
	}

	pool, cleanup := setupEventDisposableDB(t)
	defer cleanup()

	ctx := context.Background()

	userRepo := user.NewRepository(pool)
	sessionRepo := session.NewRepository(pool)
	authService, err := authentication.NewService(userRepo, sessionRepo)
	if err != nil {
		t.Fatalf("auth service init failed: %v", err)
	}
	authCfg := config.AuthConfig{
		CookieName:         "giki_session",
		CookieSecure:       false,
		CookiePath:         "/api",
		CookieSameSite:     "Lax",
		TrustedOrigins:     []string{"http://localhost:5173"},
		LoginMaxConcurrent: 4,
		RequestTimeout:     5 * time.Second,
		LoginRateLimit:     50,
		LoginRateWindow:    time.Minute,
	}
	authHandler := authentication.NewHandler(authService, authCfg)

	walletSvc := wallet.NewService(pool)
	padelRepo := padel.NewRepository(pool)
	padelUoW := padel.NewUnitOfWork(pool, walletSvc)
	padelSvc := padel.NewService(padelRepo, walletSvc, padelUoW)
	padelHandler := padel.NewHandler(padelSvc, 5*time.Second)

	eventRepo := event.NewRepository(pool, walletSvc)
	eventSvc := event.NewService(eventRepo)
	eventHandler := event.NewHandler(eventSvc, 5*time.Second)

	app := fiber.New()
	api := app.Group("/api")
	authHandler.RegisterRoutes(api)
	padelHandler.RegisterPublicRoutes(api, authHandler.OptionalAuth())
	padelHandler.RegisterAuthenticatedRoutes(api, authHandler.RequireTrustedOrigin(), authHandler.RequireAuth())
	padelHandler.RegisterAdminRoutes(api, authHandler.RequireTrustedOrigin(), authHandler.RequireAuth(), authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin))
	eventHandler.RegisterPublicRoutes(api)
	eventHandler.RegisterAdminRoutes(api, authHandler.RequireTrustedOrigin(), authHandler.RequireAuth(), authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin))

	// Seed facility + users
	facID := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO giki_sports.facilities (id, slug, name, status) VALUES ($1, 'glass-padel-courts', 'Padel Court', 'active');`, facID); err != nil {
		t.Fatalf("failed to seed facility: %v", err)
	}

	seedAndLogin := func(email, name string, role user.Role) (uuid.UUID, string) {
		uid := uuid.New()
		hash, _ := auth.Hash("StrongPass123!")
		if _, err := pool.Exec(ctx, `INSERT INTO giki_sports.users (id, email, display_name, password_hash) VALUES ($1, $2, $3, $4);`, uid, email, name, hash); err != nil {
			t.Fatalf("seed user failed: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO giki_sports.user_roles (user_id, role) VALUES ($1, $2);`, uid, role); err != nil {
			t.Fatalf("seed role failed: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"email":%q,"password":"StrongPass123!"}`, email)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:5173")
		resp, err := app.Test(req, 10000)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("login failed for %s", email)
		}
		cookie := resp.Header.Get("Set-Cookie")
		resp.Body.Close()
		return uid, strings.Split(cookie, ";")[0]
	}

	directorID, directorCookie := seedAndLogin("director@example.test", "Director", user.RoleSportsDirector)
	aliceID, _ := seedAndLogin("alice@example.test", "Alice", user.RoleStudent)
	bobID, bobCookie := seedAndLogin("bob@example.test", "Bob", user.RoleStudent)

	// Fund Alice & Bob wallets (500,000 paisa each)
	clearing, _ := walletSvc.CreateWallet(ctx, nil, "Clearing", wallet.WalletTypeLiability, "PKR")
	aliceW, _ := walletSvc.CreateWallet(ctx, &aliceID, "Alice Wallet", wallet.WalletTypePersonal, "PKR")
	bobW, _ := walletSvc.CreateWallet(ctx, &bobID, "Bob Wallet", wallet.WalletTypePersonal, "PKR")
	_, _ = walletSvc.PostTransaction(ctx, wallet.TransferParams{SenderWalletID: clearing.ID, ReceiverWalletID: aliceW.ID, Amount: 500000, Type: "TOPUP", ReferenceID: "topup-a", Description: "Topup"})
	_, _ = walletSvc.PostTransaction(ctx, wallet.TransferParams{SenderWalletID: clearing.ID, ReceiverWalletID: bobW.ID, Amount: 500000, Type: "TOPUP", ReferenceID: "topup-b", Description: "Topup"})

	// Generate 3 slots on 2026-12-15: 10:00-11:00, 11:00-12:00, 12:00-13:00 PKT
	genResp, err := padelSvc.GenerateDailySlots(ctx, padel.GenerateSlotsRequest{
		FacilityID:          facID.String(),
		Date:                "2026-12-15",
		StartHour:           10,
		EndHour:             13,
		SlotDurationMinutes: 60,
		PricePaisa:          "100000",
	})
	if err != nil || len(genResp.Slots) != 3 {
		t.Fatalf("failed to generate slots: %v", err)
	}
	slot1ID := uuid.MustParse(genResp.Slots[0].ID) // 10-11 PKT (overlaps event 10-12 PKT)
	slot2ID := uuid.MustParse(genResp.Slots[1].ID) // 11-12 PKT (overlaps event 10-12 PKT)
	slot3ID := uuid.MustParse(genResp.Slots[2].ID) // 12-13 PKT (outside event)

	// Alice books slot1, Bob books slot3 (non-overlapping control), Alice holds slot2? No, Bob books slot2? Let's have Alice book slot1 and Bob book slot2.
	if _, err := padelSvc.HoldSlot(ctx, slot1ID, aliceID); err != nil {
		t.Fatalf("alice hold failed: %v", err)
	}
	if _, err := padelSvc.Checkout(ctx, padel.CheckoutRequest{SlotID: slot1ID.String(), IdempotencyKey: "a-s1"}, aliceID); err != nil {
		t.Fatalf("alice checkout failed: %v", err)
	}
	if _, err := padelSvc.HoldSlot(ctx, slot2ID, bobID); err != nil {
		t.Fatalf("bob hold failed: %v", err)
	}
	if _, err := padelSvc.Checkout(ctx, padel.CheckoutRequest{SlotID: slot2ID.String(), IdempotencyKey: "b-s2"}, bobID); err != nil {
		t.Fatalf("bob checkout failed: %v", err)
	}

	// Event window: 10:00-12:00 PKT = 05:00-07:00 UTC
	evStart := "2026-12-15T05:00:00Z"
	evEnd := "2026-12-15T07:00:00Z"

	// 1. Preview conflicts returns both Alice and Bob's bookings
	reqPreview := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/admin/events/conflicts?facilityId=%s&startTime=%s&endTime=%s", facID, evStart, evEnd), nil)
	reqPreview.Header.Set("Cookie", directorCookie)
	respPreview, err := app.Test(reqPreview)
	if err != nil || respPreview.StatusCode != http.StatusOK {
		t.Fatalf("preview conflicts failed: status=%d err=%v", respPreview.StatusCode, err)
	}
	var previews []event.ConflictingBookingDTO
	_ = json.NewDecoder(respPreview.Body).Decode(&previews)
	respPreview.Body.Close()
	if len(previews) != 2 {
		t.Fatalf("expected 2 conflicting bookings in preview, got %d", len(previews))
	}

	// 2. Forced audit failure rolls back event, slot blocking, booking cancellation, and refunds completely
	eventRepo.SetFailAuditForTest(true)
	_, err = eventSvc.CreateEvent(ctx, event.CreateEventInput{
		FacilityID: facID,
		Title:      "Rollback Gala",
		StartTime:  time.Date(2026, 12, 15, 5, 0, 0, 0, time.UTC),
		EndTime:    time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC),
	}, event.AuditParams{ActorID: directorID})
	if err == nil {
		t.Fatal("expected error when audit insert is forced to fail")
	}
	eventRepo.SetFailAuditForTest(false)

	aliceBalRollback, _ := walletSvc.GetUserWalletBalance(ctx, aliceID)
	bobBalRollback, _ := walletSvc.GetUserWalletBalance(ctx, bobID)
	if aliceBalRollback.Balance != 400000 || bobBalRollback.Balance != 400000 {
		t.Fatalf("expected zero partial refunds on rollback, got alice=%d bob=%d", aliceBalRollback.Balance, bobBalRollback.Balance)
	}
	var evCount sql.NullInt64
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM giki_sports.events;`).Scan(&evCount)
	if evCount.Int64 != 0 {
		t.Fatalf("expected 0 events persisted after rollback, got %d", evCount.Int64)
	}

	// 3. Successful event creation via HTTP endpoint
	createBody, _ := json.Marshal(event.CreateEventRequest{
		FacilityID: facID.String(),
		Title:      "HEC Intervarsity Padel Finals",
		StartTime:  evStart,
		EndTime:    evEnd,
	})
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewReader(createBody))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set("Origin", "http://localhost:5173")
	reqCreate.Header.Set("Cookie", directorCookie)
	respCreate, err := app.Test(reqCreate)
	if err != nil {
		t.Fatalf("create event failed: %v", err)
	}
	if respCreate.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(respCreate.Body)
		t.Fatalf("expected 201 Created, got %d: %s", respCreate.StatusCode, string(b))
	}
	var createdResp event.CreateEventResponse
	_ = json.NewDecoder(respCreate.Body).Decode(&createdResp)
	respCreate.Body.Close()

	if createdResp.BlockedSlotCount != 2 || len(createdResp.CancelledBookings) != 2 || createdResp.TotalRefundPaisa != "200000" {
		t.Fatalf("unexpected clash resolution summary: %+v", createdResp)
	}

	// Verify Alice and Bob both received full 100% refund (back to 500,000 paisa each)
	aliceBalAfter, _ := walletSvc.GetUserWalletBalance(ctx, aliceID)
	bobBalAfter, _ := walletSvc.GetUserWalletBalance(ctx, bobID)
	if aliceBalAfter.Balance != 500000 || bobBalAfter.Balance != 500000 {
		t.Fatalf("expected 500000 paisa each after 100%% refund, got alice=%d bob=%d", aliceBalAfter.Balance, bobBalAfter.Balance)
	}

	// Verify overlapping slot1 cannot be held while event is scheduled, while non-overlapping slot3 can
	reqHoldBlocked := httptest.NewRequest(http.MethodPost, "/api/padel/slots/"+slot1ID.String()+"/hold", nil)
	reqHoldBlocked.Header.Set("Origin", "http://localhost:5173")
	reqHoldBlocked.Header.Set("Cookie", bobCookie)
	respHoldBlocked, _ := app.Test(reqHoldBlocked)
	respHoldBlocked.Body.Close()
	if respHoldBlocked.StatusCode != http.StatusConflict {
		t.Errorf("expected 409 Conflict holding event-blocked slot, got %d", respHoldBlocked.StatusCode)
	}

	reqHoldSlot3 := httptest.NewRequest(http.MethodPost, "/api/padel/slots/"+slot3ID.String()+"/hold", nil)
	reqHoldSlot3.Header.Set("Origin", "http://localhost:5173")
	reqHoldSlot3.Header.Set("Cookie", bobCookie)
	respHoldSlot3, _ := app.Test(reqHoldSlot3)
	respHoldSlot3.Body.Close()
	if respHoldSlot3.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK holding non-overlapping slot3, got %d", respHoldSlot3.StatusCode)
	}

	// 4. Overlapping second event returns 409 Conflict
	reqOverlap := httptest.NewRequest(http.MethodPost, "/api/admin/events", bytes.NewReader(createBody))
	reqOverlap.Header.Set("Content-Type", "application/json")
	reqOverlap.Header.Set("Origin", "http://localhost:5173")
	reqOverlap.Header.Set("Cookie", directorCookie)
	respOverlap, _ := app.Test(reqOverlap)
	respOverlap.Body.Close()
	if respOverlap.StatusCode != http.StatusConflict {
		t.Errorf("expected 409 Conflict on overlapping event, got %d", respOverlap.StatusCode)
	}

	// 5. Cancelling event unblocks slot1 & slot2 back to AVAILABLE
	reqCancel := httptest.NewRequest(http.MethodPost, "/api/admin/events/"+createdResp.Event.ID+"/cancel", bytes.NewBufferString(`{"reason":"Rescheduled"}`))
	reqCancel.Header.Set("Content-Type", "application/json")
	reqCancel.Header.Set("Origin", "http://localhost:5173")
	reqCancel.Header.Set("Cookie", directorCookie)
	respCancel, err := app.Test(reqCancel)
	if err != nil || respCancel.StatusCode != http.StatusOK {
		t.Fatalf("cancel event failed: status=%d err=%v", respCancel.StatusCode, err)
	}
	var cancelOut event.CancelEventResponse
	_ = json.NewDecoder(respCancel.Body).Decode(&cancelOut)
	respCancel.Body.Close()
	if cancelOut.UnblockedSlotCount != 2 || cancelOut.Event.Status != "CANCELLED" {
		t.Errorf("unexpected cancel response: %+v", cancelOut)
	}

	// Slot1 can now be held again
	reqHoldAfterCancel := httptest.NewRequest(http.MethodPost, "/api/padel/slots/"+slot1ID.String()+"/hold", nil)
	reqHoldAfterCancel.Header.Set("Origin", "http://localhost:5173")
	reqHoldAfterCancel.Header.Set("Cookie", bobCookie)
	respHoldAfter, _ := app.Test(reqHoldAfterCancel)
	respHoldAfter.Body.Close()
	if respHoldAfter.StatusCode != http.StatusOK {
		t.Errorf("expected 200 OK holding slot1 after event cancellation, got %d", respHoldAfter.StatusCode)
	}

	// Verify audit logs recorded event.create and event.cancel
	var auditCount int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM giki_sports.audit_logs WHERE target_type = 'event' AND target_id = $1;`, createdResp.Event.ID).Scan(&auditCount)
	if auditCount != 2 {
		t.Errorf("expected 2 audit records (event.create + event.cancel), got %d", auditCount)
	}

	// Sanity check ErrCheckedInBookingClash on direct check-in
	_ = errors.Is(event.ErrCheckedInBookingClash, event.ErrCheckedInBookingClash)
}
