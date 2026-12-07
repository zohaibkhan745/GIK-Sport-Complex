package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"giki-sports-backend/internal/authentication"
)

const (
	maxInitiateBodyBytes = 4096
	maxCallbackBodyBytes = 16384
)

type paymentService interface {
	InitiateTopUp(ctx context.Context, userID uuid.UUID, amountPaisa int64, description string) (*InitiateTopUpResult, error)
	ListMyIntents(ctx context.Context, userID uuid.UUID) ([]TopUpIntent, error)
	HandleCallback(ctx context.Context, payload map[string]string, ipAddress, userAgent string) (*CallbackProcessResult, error)
}

// Handler exposes HTTP endpoints for online wallet top-up initiation, intent history, and verified callbacks.
type Handler struct {
	service      paymentService
	queryTimeout time.Duration
}

// NewHandler constructs a payment Handler with bounded request timeouts.
func NewHandler(service paymentService, queryTimeout time.Duration) *Handler {
	if queryTimeout <= 0 {
		queryTimeout = 5 * time.Second
	}
	return &Handler{
		service:      service,
		queryTimeout: queryTimeout,
	}
}

// RegisterProtectedRoutes mounts session-authenticated payment initiation and history endpoints.
func (h *Handler) RegisterProtectedRoutes(router fiber.Router, requireOrigin, requireAuth fiber.Handler) {
	router.Post("/payments/topup/initiate", requireOrigin, requireAuth, h.InitiateTopUp)
	router.Get("/payments/topup/me", requireAuth, h.ListMyIntents)
}

// RegisterCallbackRoutes mounts the HMAC-SHA256 authenticated gateway callback endpoint.
func (h *Handler) RegisterCallbackRoutes(router fiber.Router) {
	router.Post("/payments/jazzcash/callback", h.JazzCashCallback)
}

// InitiateTopUp handles POST /api/payments/topup/initiate.
func (h *Handler) InitiateTopUp(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Get("Content-Type"))), "application/json") {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(ErrorResponse{Error: "content type must be application/json"})
	}

	rawBody := c.Body()
	if len(rawBody) == 0 || len(rawBody) > maxInitiateBodyBytes {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "request body must be valid JSON up to 4KB"})
	}

	var req InitiateTopUpRequest
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid JSON request body"})
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid JSON request body"})
	}

	if req.AmountPaisa <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: ErrInvalidAmount.Error()})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	res, err := h.service.InitiateTopUp(ctx, principal.User.ID, req.AmountPaisa, req.Description)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidAmount):
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, ErrUserNotFound):
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			log.Printf("[WARN] Top-up initiation timed out for user %s: %v", principal.User.ID, err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
		default:
			log.Printf("[ERROR] Top-up initiation failed for user %s: %v", principal.User.ID, err)
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
		}
	}

	return c.Status(fiber.StatusCreated).JSON(InitiateTopUpHTTPResponse{
		IntentID:    res.Intent.ID.String(),
		Provider:    res.Intent.Provider,
		TxnRefNo:    res.Intent.TxnRefNo,
		AmountPaisa: strconv.FormatInt(res.Intent.AmountPaisa, 10),
		Currency:    res.Intent.Currency,
		Status:      string(res.Intent.Status),
		ActionURL:   res.Checkout.ActionURL,
		Method:      res.Checkout.Method,
		Fields:      res.Checkout.Fields,
	})
}

// ListMyIntents handles GET /api/payments/topup/me strictly for the authenticated user.
func (h *Handler) ListMyIntents(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	principal, ok := authentication.GetPrincipal(c)
	if !ok || principal == nil || principal.User == nil || principal.User.ID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "unauthorized: authentication required"})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	intents, err := h.service.ListMyIntents(ctx, principal.User.ID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
		}
		log.Printf("[ERROR] Listing payment intents failed for user %s: %v", principal.User.ID, err)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
	}

	dtos := make([]TopUpIntentDTO, 0, len(intents))
	for _, intent := range intents {
		var walletTxStr *string
		if intent.WalletTransactionID != nil {
			s := intent.WalletTransactionID.String()
			walletTxStr = &s
		}
		var completedStr *string
		if intent.CompletedAt != nil {
			s := intent.CompletedAt.UTC().Format(time.RFC3339)
			completedStr = &s
		}
		dtos = append(dtos, TopUpIntentDTO{
			ID:                  intent.ID.String(),
			Provider:            intent.Provider,
			TxnRefNo:            intent.TxnRefNo,
			AmountPaisa:         strconv.FormatInt(intent.AmountPaisa, 10),
			Currency:            intent.Currency,
			Status:              string(intent.Status),
			GatewayRRN:          intent.GatewayRRN,
			ResponseCode:        intent.ResponseCode,
			ResponseMessage:     intent.ResponseMessage,
			WalletTransactionID: walletTxStr,
			CompletedAt:         completedStr,
			CreatedAt:           intent.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	return c.Status(fiber.StatusOK).JSON(TopUpHistoryResponse{Intents: dtos})
}

// JazzCashCallback handles POST /api/payments/jazzcash/callback for both form-encoded and JSON notifications.
func (h *Handler) JazzCashCallback(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")

	payload, statusErr, err := parseCallbackPayload(c)
	if err != nil {
		return c.Status(statusErr).JSON(ErrorResponse{Error: err.Error()})
	}

	ctx, cancel := requestContext(c, h.queryTimeout)
	defer cancel()

	res, err := h.service.HandleCallback(ctx, payload, c.IP(), c.Get("User-Agent"))
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidSignature), errors.Is(err, ErrMerchantMismatch):
			return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, ErrInvalidCallbackPayload):
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, ErrIntentNotFound):
			return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, ErrAmountMismatch), errors.Is(err, ErrInvalidIntentState):
			return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "service unavailable: request timed out"})
		default:
			log.Printf("[ERROR] JazzCash callback processing failed: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "internal server error"})
		}
	}

	var walletTxStr *string
	if res.WalletTransactionID != nil {
		s := res.WalletTransactionID.String()
		walletTxStr = &s
	}

	msg := "callback processed"
	switch res.Status {
	case IntentStatusSucceeded:
		if res.AlreadyCredited {
			msg = "payment already credited"
		} else {
			msg = "wallet credited successfully"
		}
	case IntentStatusFailed:
		msg = "payment failed at gateway; no funds credited"
	case IntentStatusPending:
		msg = "payment pending confirmation"
	}

	return c.Status(fiber.StatusOK).JSON(CallbackHTTPResponse{
		TxnRefNo:            res.TxnRefNo,
		Status:              string(res.Status),
		AmountPaisa:         strconv.FormatInt(res.AmountPaisa, 10),
		WalletTransactionID: walletTxStr,
		AlreadyCredited:     res.AlreadyCredited,
		Message:             msg,
	})
}

func parseCallbackPayload(c *fiber.Ctx) (map[string]string, int, error) {
	rawBody := c.Body()
	if len(rawBody) == 0 || len(rawBody) > maxCallbackBodyBytes {
		return nil, fiber.StatusBadRequest, ErrInvalidCallbackPayload
	}

	ct := strings.ToLower(strings.TrimSpace(c.Get("Content-Type")))
	switch {
	case strings.HasPrefix(ct, "application/json"):
		var payload map[string]string
		dec := json.NewDecoder(bytes.NewReader(rawBody))
		if err := dec.Decode(&payload); err != nil {
			return nil, fiber.StatusBadRequest, ErrInvalidCallbackPayload
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			return nil, fiber.StatusBadRequest, ErrInvalidCallbackPayload
		}
		if len(payload) == 0 {
			return nil, fiber.StatusBadRequest, ErrInvalidCallbackPayload
		}
		return payload, 0, nil

	case strings.HasPrefix(ct, "application/x-www-form-urlencoded"):
		values, err := url.ParseQuery(string(rawBody))
		if err != nil || len(values) == 0 || len(values) > 100 {
			return nil, fiber.StatusBadRequest, ErrInvalidCallbackPayload
		}
		payload := make(map[string]string, len(values))
		for k, vals := range values {
			if len(vals) > 0 {
				payload[k] = vals[0]
			}
		}
		return payload, 0, nil

	default:
		return nil, fiber.StatusUnsupportedMediaType, errors.New("content type must be application/json or application/x-www-form-urlencoded")
	}
}

func requestContext(c *fiber.Ctx, timeout time.Duration) (context.Context, context.CancelFunc) {
	parent := c.UserContext()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}
