package authentication

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/user"
)

// fakeUserCreator is a controllable UserCreator for fast unit tests.
type fakeUserCreator struct {
	createFn func(ctx context.Context, email, displayName, passwordHash string, role user.Role) (*user.User, error)

	calls     int
	lastEmail string
	lastName  string
	lastHash  string
	lastRole  user.Role
}

func (f *fakeUserCreator) CreateWithRole(ctx context.Context, email, displayName, passwordHash string, role user.Role) (*user.User, error) {
	f.calls++
	f.lastEmail = email
	f.lastName = displayName
	f.lastHash = passwordHash
	f.lastRole = role
	if f.createFn != nil {
		return f.createFn(ctx, email, displayName, passwordHash, role)
	}
	return &user.User{
		ID:          uuid.New(),
		Email:       email,
		DisplayName: displayName,
		Status:      user.StatusActive,
		Roles:       []user.Role{role},
	}, nil
}

func newTestRegistrationService(users UserCreator) *RegistrationService {
	return &RegistrationService{
		users: users,
		hashFn: func(password string) (string, error) {
			return "hashed:" + password, nil
		},
	}
}

func TestRegistrationService_Register_CreatesStudentWithNormalizedInput(t *testing.T) {
	fake := &fakeUserCreator{}
	svc := newTestRegistrationService(fake)

	created, err := svc.Register(context.Background(), "  New.Student@GIKI.edu.pk ", "  Ayesha Khan  ", "  secret pass 1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("expected 1 create call, got %d", fake.calls)
	}
	if fake.lastEmail != "new.student@giki.edu.pk" {
		t.Errorf("email not normalized: %q", fake.lastEmail)
	}
	if fake.lastName != "Ayesha Khan" {
		t.Errorf("display name not trimmed: %q", fake.lastName)
	}
	if fake.lastRole != user.RoleStudent {
		t.Errorf("expected student role, got %q", fake.lastRole)
	}
	// Passwords must be hashed, never stored raw, and never trimmed.
	if fake.lastHash != "hashed:  secret pass 1" {
		t.Errorf("unexpected hash input: %q", fake.lastHash)
	}
	if created == nil || created.Email != "new.student@giki.edu.pk" {
		t.Errorf("unexpected created user: %+v", created)
	}
}

func TestRegistrationService_Register_Validation(t *testing.T) {
	tests := []struct {
		name        string
		email       string
		displayName string
		password    string
	}{
		{"empty email", "", "Ayesha Khan", "longenough1"},
		{"no at sign", "not-an-email", "Ayesha Khan", "longenough1"},
		{"no domain dot", "user@localhost", "Ayesha Khan", "longenough1"},
		{"display name form", "Ayesha <a@giki.edu.pk>", "Ayesha Khan", "longenough1"},
		{"name too short", "a@giki.edu.pk", "A", "longenough1"},
		{"blank name", "a@giki.edu.pk", "   ", "longenough1"},
		{"control char in name", "a@giki.edu.pk", "Ayesha\nKhan", "longenough1"},
		{"short password", "a@giki.edu.pk", "Ayesha Khan", "short"},
		{"huge password", "a@giki.edu.pk", "Ayesha Khan", strings.Repeat("x", 2000)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeUserCreator{}
			svc := newTestRegistrationService(fake)

			_, err := svc.Register(context.Background(), tt.email, tt.displayName, tt.password)

			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected *ValidationError, got %v", err)
			}
			if fake.calls != 0 {
				t.Errorf("repository must not be called on invalid input, got %d calls", fake.calls)
			}
		})
	}
}

func TestRegistrationService_Register_DuplicateEmail(t *testing.T) {
	fake := &fakeUserCreator{
		createFn: func(ctx context.Context, email, displayName, passwordHash string, role user.Role) (*user.User, error) {
			return nil, user.ErrEmailTaken
		},
	}
	svc := newTestRegistrationService(fake)

	_, err := svc.Register(context.Background(), "a@giki.edu.pk", "Ayesha Khan", "longenough1")
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("expected ErrEmailTaken, got %v", err)
	}
}

func setupRegistrationTestApp(t *testing.T, registrar Registrar) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	handler := NewRegistrationHandler(registrar, defaultTestAuthConfig())
	handler.RegisterRoutes(app.Group("/api"))
	return app
}

func doRegisterRequest(t *testing.T, app *fiber.App, origin, contentType, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("unexpected app.Test error: %v", err)
	}
	return resp
}

func TestRegistrationHandler_StatusMapping(t *testing.T) {
	const validBody = `{"email":"a@giki.edu.pk","displayName":"Ayesha Khan","password":"longenough1"}`

	tests := []struct {
		name        string
		origin      string
		contentType string
		body        string
		createErr   error
		wantStatus  int
	}{
		{"created", "http://localhost:5173", "application/json", validBody, nil, http.StatusCreated},
		{"untrusted origin", "http://evil.example", "application/json", validBody, nil, http.StatusForbidden},
		{"missing origin", "", "application/json", validBody, nil, http.StatusForbidden},
		{"wrong content type", "http://localhost:5173", "text/plain", validBody, nil, http.StatusUnsupportedMediaType},
		{"malformed json", "http://localhost:5173", "application/json", "{nope", nil, http.StatusBadRequest},
		{"validation error", "http://localhost:5173", "application/json", `{"email":"bad","displayName":"Ayesha Khan","password":"longenough1"}`, nil, http.StatusBadRequest},
		{"duplicate email", "http://localhost:5173", "application/json", validBody, user.ErrEmailTaken, http.StatusConflict},
		{"internal error", "http://localhost:5173", "application/json", validBody, errors.New("db down"), http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeUserCreator{}
			if tt.createErr != nil {
				createErr := tt.createErr
				fake.createFn = func(ctx context.Context, email, displayName, passwordHash string, role user.Role) (*user.User, error) {
					return nil, createErr
				}
			}
			app := setupRegistrationTestApp(t, newTestRegistrationService(fake))

			resp := doRegisterRequest(t, app, tt.origin, tt.contentType, tt.body)
			defer resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("expected status %d, got %d", tt.wantStatus, resp.StatusCode)
			}
			if tt.wantStatus == http.StatusCreated {
				if got := resp.Header.Get("Set-Cookie"); got != "" {
					t.Errorf("registration must not set a session cookie, got %q", got)
				}
			}
		})
	}
}
