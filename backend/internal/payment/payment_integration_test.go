//go:build integration

package payment_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/database"
	"giki-sports-backend/internal/payment"
	"giki-sports-backend/internal/wallet"
)

func setupPaymentDisposableDB(t *testing.T) (*pgxpool.Pool, func()) {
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

	dbName := fmt.Sprintf("giki_sports_disposable_payment_%d", time.Now().UnixNano())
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

func TestPaymentIntegration_JazzCashLifecycleReplayAndTampering(t *testing.T) {
	pool, cleanup := setupPaymentDisposableDB(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	aliceID := uuid.New()
	bobID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO giki_sports.users (id, email, display_name, password_hash, status)
		VALUES ($1, 'alice.pay@giki.edu.pk', 'Alice', 'h1', 'active'),
		       ($2, 'bob.pay@giki.edu.pk', 'Bob', 'h2', 'active');
	`, aliceID, bobID)
	if err != nil {
		t.Fatalf("failed to seed users: %v", err)
	}

	jcCfg := config.JazzCashConfig{
		MerchantID:    "MC_INT_TEST",
		Password:      "int_pass",
		IntegritySalt: "int_salt",
		BaseURL:       "https://sandbox.jazzcash.com.pk",
		CardPath:      "/CustomerPortal/transactionmanagement/merchantform",
		ReturnURL:     "http://localhost:5173/wallet",
	}
	adapter, err := payment.NewJazzCashAdapter(jcCfg)
	if err != nil {
		t.Fatalf("NewJazzCashAdapter failed: %v", err)
	}
	walletSvc := wallet.NewService(pool)
	repo := payment.NewRepository(pool, walletSvc)
	svc := payment.NewService(repo, adapter)

	// 1. Initiate top-up for Alice (Rs 500 = 50000 paisa)
	initRes, err := svc.InitiateTopUp(ctx, aliceID, 50000, "Integration Topup")
	if err != nil {
		t.Fatalf("InitiateTopUp failed: %v", err)
	}

	// 2. Forged signature produces zero wallet credits
	forged := map[string]string{
		"pp_MerchantID":   jcCfg.MerchantID,
		"pp_TxnRefNo":     initRes.Intent.TxnRefNo,
		"pp_Amount":       "50000",
		"pp_ResponseCode": "000",
		"pp_SecureHash":   "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF",
	}
	if _, err := svc.HandleCallback(ctx, forged, "127.0.0.1", "Test"); !errors.Is(err, payment.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}

	// 3. Twenty concurrent valid callback replays settle to 1 wallet credit (QR-04)
	validCallback := map[string]string{
		"pp_MerchantID":           jcCfg.MerchantID,
		"pp_TxnRefNo":             initRes.Intent.TxnRefNo,
		"pp_Amount":               "50000",
		"pp_TxnCurrency":          "PKR",
		"pp_ResponseCode":         "000",
		"pp_ResponseMessage":      "Approved",
		"pp_RetreivalReferenceNo": "RRN-INT-1",
	}
	validCallback["pp_SecureHash"] = adapter.ComputeSecureHash(validCallback)

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.HandleCallback(ctx, validCallback, "127.0.0.1", "Webhook"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent callback failed: %v", e)
	}

	bal, err := walletSvc.GetUserWalletBalance(ctx, aliceID)
	if err != nil {
		t.Fatalf("GetUserWalletBalance failed: %v", err)
	}
	if bal.Balance != 50000 {
		t.Fatalf("QR-04 VIOLATION: expected Alice balance 50000 after 20 replays, got %d", bal.Balance)
	}

	// 4. Verify single audit_logs entry
	var auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM giki_sports.audit_logs
		WHERE actor_id = $1 AND action = 'payment.jazzcash_credit' AND target_id = $2;
	`, aliceID, initRes.Intent.ID).Scan(&auditCount); err != nil {
		t.Fatalf("audit_logs query failed: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("expected 1 audit log record, got %d", auditCount)
	}

	// 5. Failed gateway callback marks intent FAILED and writes 0 credits
	initFail, err := svc.InitiateTopUp(ctx, bobID, 30000, "Bob Failed Topup")
	if err != nil {
		t.Fatalf("InitiateTopUp for Bob failed: %v", err)
	}
	declined := map[string]string{
		"pp_MerchantID":      jcCfg.MerchantID,
		"pp_TxnRefNo":        initFail.Intent.TxnRefNo,
		"pp_Amount":          "30000",
		"pp_TxnCurrency":     "PKR",
		"pp_ResponseCode":    "024",
		"pp_ResponseMessage": "Declined",
	}
	declined["pp_SecureHash"] = adapter.ComputeSecureHash(declined)
	resFail, err := svc.HandleCallback(ctx, declined, "127.0.0.1", "Webhook")
	if err != nil || resFail.Status != payment.IntentStatusFailed {
		t.Fatalf("expected FAILED intent, got res=%+v err=%v", resFail, err)
	}
	if _, err := walletSvc.GetUserWalletBalance(ctx, bobID); !errors.Is(err, wallet.ErrWalletNotFound) {
		t.Fatalf("expected Bob to have no credited wallet after decline, got err=%v", err)
	}

	// 6. Owner isolation on ListMyIntents
	aliceIntents, err := svc.ListMyIntents(ctx, aliceID)
	if err != nil || len(aliceIntents) != 1 || aliceIntents[0].ID != initRes.Intent.ID {
		t.Fatalf("unexpected Alice intents: %+v err=%v", aliceIntents, err)
	}
}
