package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"

	"giki-sports-backend/internal/authentication"
	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/content"
	"giki-sports-backend/internal/database"
	"giki-sports-backend/internal/event"
	"giki-sports-backend/internal/facility"
	"giki-sports-backend/internal/membership"
	"giki-sports-backend/internal/padel"
	"giki-sports-backend/internal/payment"
	"giki-sports-backend/internal/session"
	"giki-sports-backend/internal/superadmin"
	"giki-sports-backend/internal/user"
	"giki-sports-backend/internal/wallet"
)

func main() {
	// Step 1: Load and validate application and database configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("[FATAL] Configuration initialization failed: %v", err)
	}

	// Step 2: Initialize and verify PostgreSQL connection pool before accepting requests
	log.Printf("Connecting to PostgreSQL at %s:%d (database: %s, user: %s, sslmode: %s)...",
		cfg.DB.Host, cfg.DB.Port, cfg.DB.Name, cfg.DB.User, cfg.DB.SSLMode)
	dbPool, err := database.NewPool(context.Background(), cfg.DB)
	if err != nil {
		log.Fatalf("[FATAL] Database connection failed: %v", err)
	}
	defer func() {
		log.Println("Closing database connection pool...")
		dbPool.Close()
	}()
	log.Printf("✓ PostgreSQL connection pool established successfully (max_conns: %d, min_conns: %d)",
		cfg.DB.MaxConns, cfg.DB.MinConns)

	// Step 3: Initialize HTTP server

	app := fiber.New(fiber.Config{
		AppName:      "GIKI Sports Complex API v1.0",
		ServerHeader: "GoFiber/GIKI-Sports",
	})

	app.Use(logger.New(logger.Config{
		Format: "[${time}] ${status} - ${latency} ${method} ${path}\n",
	}))
	app.Use(recover.New())

	// CORS Configuration: Narrowly scoped to configured trusted origins with credentials enabled.
	// Wildcards are strictly avoided to prevent credentialed cross-site leakage.
	corsOrigins := strings.Join(cfg.Auth.TrustedOrigins, ", ")
	app.Use(cors.New(cors.Config{
		AllowOrigins:     corsOrigins,
		AllowCredentials: true,
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, X-Director-Key",
		AllowMethods:     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
	}))

	// Ensure uploads directory exists and mount static route for content media
	_ = os.MkdirAll("./uploads", 0755)
	app.Static("/uploads", "./uploads")

	// Static, Health & Readiness
	api := app.Group("/api")

	// Liveness probe: returns application process health
	api.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"status":    "online",
			"engine":    "Go Fiber v2 / fasthttp",
			"time":      time.Now().Format(time.RFC3339),
			"timestamp": time.Now().UnixMilli(),
		})
	})

	// Readiness probe: verifies live PostgreSQL database connectivity
	// Note: database readiness confirms pool ping; business schema migrations and business data persistence remain pending
	api.Get("/ready", func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		if err := dbPool.Ping(ctx); err != nil {
			log.Printf("[ERROR] Database readiness ping failed: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status":  "unavailable",
				"message": "database service unavailable",
			})
		}

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status":   "ready",
			"database": "connected",
		})
	})

	// Step 6G: Authentication Service & Handlers (PostgreSQL persistent session integration)
	// Constructed once during startup; dummy Argon2id hash is precomputed once, never per request.
	userRepo := user.NewRepository(dbPool)
	sessionRepo := session.NewRepository(dbPool)
	authService, err := authentication.NewService(userRepo, sessionRepo)
	if err != nil {
		log.Fatalf("[FATAL] Authentication service initialization failed: %v", err)
	}
	authHandler := authentication.NewHandler(authService, cfg.Auth)
	authHandler.RegisterRoutes(api)

	// Self-service sign-up: POST /api/auth/register creates student accounts only.
	registrationService := authentication.NewRegistrationService(userRepo)
	registrationHandler := authentication.NewRegistrationHandler(registrationService, cfg.Auth)
	registrationHandler.RegisterRoutes(api)

	// Facilities & Timings (PostgreSQL repository integration)
	// Step 7D: Public read routes and protected schedule update route with trusted Origin check, session auth, and role check
	facilityRepo := facility.NewRepository(dbPool)
	facilityHandler := facility.NewHandler(facilityRepo, 5*time.Second)
	facilityHandler.RegisterRoutes(api)
	facilityHandler.RegisterEligibilityRoute(api, authHandler.RequireAuth())
	facilityHandler.RegisterScheduleUpdateRoute(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)
	facilityHandler.RegisterScheduleDeleteRoute(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)
	facilityHandler.RegisterScheduleCreateRoute(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)
	facilityHandler.RegisterFacilityCreateRoute(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)
	facilityHandler.RegisterFacilityUpdateRoute(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)

	// Step 10E, 10F & 10G: Announcements & Achievements (PostgreSQL content repository integration)
	contentRepo := content.NewRepository(dbPool)
	contentHandler := content.NewHandler(contentRepo, 5*time.Second)
	contentHandler.RegisterPublicRoutes(api)
	contentHandler.RegisterDraftRoutes(api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)

	// Step 11E: Sports Digital Wallet (Owner-scoped reads & cashier counter cash top-ups)
	walletService := wallet.NewService(dbPool)
	walletHandler := wallet.NewHandler(walletService, 5*time.Second)
	walletHandler.RegisterRoutes(api, authHandler.RequireAuth())
	walletHandler.RegisterCashierRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleCashier),
	)

	// Step 12C, 12D, 12E & 12F: Padel Court Booking Engine, UnitOfWork & Background Cleaner
	padelRepo := padel.NewRepository(dbPool)
	padelUoW := padel.NewUnitOfWork(dbPool, walletService)
	padelService := padel.NewService(padelRepo, walletService, padelUoW)
	padelHandler := padel.NewHandler(padelService, 5*time.Second)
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

	// Step 12E: Start background cleaner worker to release expired holds (SE-423 §2 Table 1 No. 4)
	padelCleaner := padel.NewHoldCleanerWorker(padelRepo, padel.CleanerConfig{
		Interval:     30 * time.Second,
		BatchTimeout: 5 * time.Second,
	})
	padelCleaner.Start()

	// Phase 7 / Step 7A & 7B: 30-Day Gym Membership Management (FR-04, QR-04, QR-06, CR-06)
	membershipRepo := membership.NewRepository(dbPool)
	membershipService := membership.NewService(dbPool, membershipRepo, walletService, membership.SystemClock{})
	membershipHandler := membership.NewHandler(membershipService, 5*time.Second)
	membershipHandler.RegisterRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)

	// Module 7: Campus Event Reservations & Atomic Clash Resolution (FR-08, QR-05, FR-09)
	eventRepo := event.NewRepository(dbPool, walletService)
	eventService := event.NewService(eventRepo)
	eventHandler := event.NewHandler(eventService, 5*time.Second)
	eventHandler.RegisterPublicRoutes(api)
	eventHandler.RegisterAdminRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSportsDirector, user.RoleSuperAdmin),
	)

	// Module 5 (Chunks 5.2 & 5.3): PaymentGateway Adapter (JazzCash HMAC-SHA256) & Online Top-Ups
	paymentGateway, err := payment.NewJazzCashAdapter(cfg.Payment.JazzCash)
	if err != nil {
		log.Fatalf("[FATAL] Payment gateway initialization failed: %v", err)
	}
	paymentRepo := payment.NewRepository(dbPool, walletService)
	paymentService := payment.NewService(paymentRepo, paymentGateway)
	paymentHandler := payment.NewHandler(paymentService, 5*time.Second)
	paymentHandler.RegisterProtectedRoutes(api, authHandler.RequireTrustedOrigin(), authHandler.RequireAuth())
	paymentHandler.RegisterCallbackRoutes(api)

	// Module 1 (FR-01, QR-02, FR-09): Super Admin Director & Role Governance
	superAdminService := superadmin.NewService(userRepo)
	superAdminHandler := superadmin.NewHandler(superAdminService, 5*time.Second)
	superAdminHandler.RegisterRoutes(
		api,
		authHandler.RequireTrustedOrigin(),
		authHandler.RequireAuth(),
		authentication.RequireAnyRole(user.RoleSuperAdmin),
	)

	// Graceful shutdown handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("⚡ GIKI Sports Complex Go Backend listening on port :%s\n", cfg.Port)
		if err := app.Listen(":" + cfg.Port); err != nil {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		log.Fatalf("[FATAL] Server listener error: %v", err)
	case sig := <-sigChan:
		log.Printf("Received signal '%s'. Initiating graceful shutdown...", sig)
		padelCleaner.Stop()
		if err := app.Shutdown(); err != nil {
			log.Printf("[ERROR] Graceful shutdown error: %v", err)
		}
		log.Println("Server shutdown complete.")
	}
}
