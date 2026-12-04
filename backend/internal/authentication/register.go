package authentication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"

	"giki-sports-backend/internal/auth"
	"giki-sports-backend/internal/config"
	"giki-sports-backend/internal/user"
)

// Registration input limits.
const (
	maxRegisterEmailLength = 255
	minDisplayNameRunes    = 2
	maxDisplayNameRunes    = 100
	minRegisterPassword    = 8 // characters
)

// Registration abuse controls. Generous enough for many students sharing one campus
// network address, strict enough to stop scripted account creation.
const (
	registerRateLimit      = 20
	registerRateWindow     = 10 * time.Minute
	registerMaxConcurrency = 2 // Argon2id hashing is CPU/RAM heavy
)

// ErrEmailTaken indicates that an account with the supplied email already exists.
var ErrEmailTaken = errors.New("authentication: email already registered")

// ValidationError describes a problem with user-supplied registration input.
// Its message is safe to show directly to the end user.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// RegisterRequest defines the public JSON payload required to create an account.
type RegisterRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

// UserCreator defines the consumer-owned persistence operation needed to create an account.
type UserCreator interface {
	CreateWithRole(ctx context.Context, email, displayName, passwordHash string, role user.Role) (*user.User, error)
}

// Registrar defines the domain operation required by the registration HTTP handler.
type Registrar interface {
	Register(ctx context.Context, email, displayName, password string) (*user.User, error)
}

// RegistrationService validates new-account input, hashes the password with Argon2id,
// and persists the account.
//
// SECURITY: self-service registration ONLY ever grants the student role. Elevated roles
// (faculty, sports_director, super_admin) can never be requested through this path.
type RegistrationService struct {
	users  UserCreator
	hashFn func(password string) (string, error)
}

// NewRegistrationService constructs a RegistrationService backed by the provided UserCreator.
func NewRegistrationService(users UserCreator) *RegistrationService {
	return &RegistrationService{users: users, hashFn: auth.Hash}
}

// validateRegistration normalizes and validates registration input.
// It returns the normalized email and trimmed display name.
func validateRegistration(email, displayName, password string) (string, string, error) {
	normalizedEmail := user.NormalizeEmail(email)
	if normalizedEmail == "" {
		return "", "", &ValidationError{Message: "email address is required"}
	}
	if len(normalizedEmail) > maxRegisterEmailLength {
		return "", "", &ValidationError{Message: "email address is too long"}
	}
	addr, err := mail.ParseAddress(normalizedEmail)
	if err != nil || addr.Address != normalizedEmail {
		return "", "", &ValidationError{Message: "please enter a valid email address"}
	}
	atIndex := strings.LastIndex(normalizedEmail, "@")
	if atIndex < 1 || !strings.Contains(normalizedEmail[atIndex+1:], ".") {
		return "", "", &ValidationError{Message: "please enter a valid email address"}
	}

	name := strings.TrimSpace(displayName)
	nameRunes := utf8.RuneCountInString(name)
	if nameRunes < minDisplayNameRunes {
		return "", "", &ValidationError{Message: "full name must be at least 2 characters"}
	}
	if nameRunes > maxDisplayNameRunes {
		return "", "", &ValidationError{Message: "full name must be at most 100 characters"}
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", "", &ValidationError{Message: "full name contains invalid characters"}
		}
	}

	// Passwords are never trimmed; the exact bytes entered are hashed.
	if utf8.RuneCountInString(password) < minRegisterPassword {
		return "", "", &ValidationError{Message: "password must be at least 8 characters"}
	}
	if len(password) > auth.MaxPasswordLength {
		return "", "", &ValidationError{Message: "password is too long"}
	}

	return normalizedEmail, name, nil
}

// Register creates a new student account.
// Returns *ValidationError for bad input and ErrEmailTaken for duplicate emails.
func (s *RegistrationService) Register(ctx context.Context, email, displayName, password string) (*user.User, error) {
	normalizedEmail, name, err := validateRegistration(email, displayName, password)
	if err != nil {
		return nil, err
	}

	hash, err := s.hashFn(password)
	if err != nil {
		return nil, fmt.Errorf("authentication: password hashing failed: %w", err)
	}

	created, err := s.users.CreateWithRole(ctx, normalizedEmail, name, hash, user.RoleStudent)
	if err != nil {
		if errors.Is(err, user.ErrEmailTaken) {
			return nil, ErrEmailTaken
		}
		return nil, fmt.Errorf("authentication: account creation failed: %w", err)
	}

	return created, nil
}

// RegistrationHandler orchestrates the HTTP endpoint for creating new accounts.
type RegistrationHandler struct {
	registrar      Registrar
	trustedOrigins []string
	requestTimeout time.Duration
	concurrencySem chan struct{}
	rateLimiter    fiber.Handler
}

// NewRegistrationHandler constructs a RegistrationHandler using the shared AuthConfig.
func NewRegistrationHandler(registrar Registrar, cfg config.AuthConfig) *RegistrationHandler {
	reqTimeout := cfg.RequestTimeout
	if reqTimeout <= 0 {
		reqTimeout = 5 * time.Second
	}

	maxConcurrent := cfg.LoginMaxConcurrent
	if maxConcurrent <= 0 || maxConcurrent > registerMaxConcurrency {
		maxConcurrent = registerMaxConcurrency
	}

	rateLimiterMiddleware := limiter.New(limiter.Config{
		Max:        registerRateLimit,
		Expiration: registerRateWindow,
		KeyGenerator: func(c *fiber.Ctx) string {
			return c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			c.Set("Cache-Control", "no-store")
			c.Set("Pragma", "no-cache")
			return c.Status(fiber.StatusTooManyRequests).JSON(ErrorResponse{
				Error: "too many sign-up attempts; please try again later",
			})
		},
	})

	return &RegistrationHandler{
		registrar:      registrar,
		trustedOrigins: cfg.TrustedOrigins,
		requestTimeout: reqTimeout,
		concurrencySem: make(chan struct{}, maxConcurrent),
		rateLimiter:    rateLimiterMiddleware,
	}
}

// RegisterRoutes registers POST /auth/register on the provided Fiber router.
func (h *RegistrationHandler) RegisterRoutes(router fiber.Router) {
	authGroup := router.Group("/auth")
	authGroup.Post("/register", RequireTrustedOrigin(h.trustedOrigins), h.rateLimiter, h.Register)
}

// Register handles POST /api/auth/register.
// Creates a student account and returns the public user profile. It does NOT start a
// session; the client signs in afterwards through POST /api/auth/login.
func (h *RegistrationHandler) Register(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	mediaType, _, _ := mime.ParseMediaType(c.Get("Content-Type"))
	if mediaType != "application/json" {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{
			Error: "unsupported media type: Content-Type must be application/json",
		})
	}

	body := c.Body()
	if len(body) > 4096 {
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(ErrorResponse{
			Error: "request body too large",
		})
	}

	var req RegisterRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
			Error: "malformed request payload",
		})
	}

	// Bounded concurrency for CPU/RAM-heavy Argon2id hashing.
	select {
	case h.concurrencySem <- struct{}{}:
		defer func() { <-h.concurrencySem }()
	default:
		c.Set("Retry-After", "1")
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
			Error: "service is busy; please retry shortly",
		})
	}

	ctx, cancel := context.WithTimeout(c.Context(), h.requestTimeout)
	defer cancel()

	created, err := h.registrar.Register(ctx, req.Email, req.DisplayName, req.Password)
	if err != nil {
		var validationErr *ValidationError
		switch {
		case errors.As(err, &validationErr):
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
				Error: validationErr.Message,
			})
		case errors.Is(err, ErrEmailTaken):
			return c.Status(fiber.StatusConflict).JSON(ErrorResponse{
				Error: "an account with this email address already exists",
			})
		case errors.Is(err, context.DeadlineExceeded):
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{
				Error: "service unavailable: request timed out",
			})
		default:
			// Redacted diagnostic: never print passwords or the submitted email address.
			log.Printf("[ERROR] Account registration failure: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
				Error: "internal server error",
			})
		}
	}

	return c.Status(fiber.StatusCreated).JSON(ToUserResponse(created))
}
