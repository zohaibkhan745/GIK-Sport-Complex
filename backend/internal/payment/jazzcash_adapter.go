package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"giki-sports-backend/internal/config"
)

var pktLocation = loadPKTLocation()

func loadPKTLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Karachi")
	if err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("PKT", 5*3600)
}

// JazzCashAdapter implements PaymentGateway for JazzCash Pakistan using HMAC-SHA256 pp_* parameter signing.
type JazzCashAdapter struct {
	merchantID    string
	password      string
	integritySalt string
	baseURL       string
	cardPath      string
	returnURL     string
	nowFn         func() time.Time
}

// NewJazzCashAdapter constructs a validated JazzCashAdapter from application configuration.
func NewJazzCashAdapter(cfg config.JazzCashConfig) (*JazzCashAdapter, error) {
	merchantID := strings.TrimSpace(cfg.MerchantID)
	password := strings.TrimSpace(cfg.Password)
	salt := strings.TrimSpace(cfg.IntegritySalt)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cardPath := strings.TrimSpace(cfg.CardPath)
	returnURL := strings.TrimSpace(cfg.ReturnURL)

	if merchantID == "" || password == "" || salt == "" || baseURL == "" || !strings.HasPrefix(cardPath, "/") || returnURL == "" {
		return nil, ErrInvalidGatewayConfig
	}

	return &JazzCashAdapter{
		merchantID:    merchantID,
		password:      password,
		integritySalt: salt,
		baseURL:       baseURL,
		cardPath:      cardPath,
		returnURL:     returnURL,
		nowFn:         time.Now,
	}, nil
}

// ProviderName identifies this PaymentGateway adapter.
func (a *JazzCashAdapter) ProviderName() string {
	return "jazzcash"
}

// InitiateTopUp produces a signed hosted-checkout form payload for JazzCash in Asia/Karachi (PKT) time.
func (a *JazzCashAdapter) InitiateTopUp(ctx context.Context, req InitiateRequest) (*InitiateResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.AmountPaisa <= 0 {
		return nil, ErrInvalidAmount
	}
	txnRef := strings.TrimSpace(req.TxnRefNo)
	if txnRef == "" {
		return nil, fmt.Errorf("%w: txnRefNo is required", ErrInvalidCallbackPayload)
	}

	currency := strings.TrimSpace(req.Currency)
	if currency == "" {
		currency = "PKR"
	}
	returnURL := strings.TrimSpace(req.ReturnURL)
	if returnURL == "" {
		returnURL = a.returnURL
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = "GIKI Sports Complex Wallet Top-Up"
	}
	billRef := strings.TrimSpace(req.BillRef)
	if billRef == "" {
		billRef = txnRef
	}

	nowPKT := a.nowFn().In(pktLocation)
	expiryPKT := nowPKT.Add(15 * time.Minute)

	fields := map[string]string{
		"pp_Version":           "1.1",
		"pp_TxnType":           "MPAY",
		"pp_Language":          "EN",
		"pp_MerchantID":        a.merchantID,
		"pp_Password":          a.password,
		"pp_TxnRefNo":          txnRef,
		"pp_Amount":            strconv.FormatInt(req.AmountPaisa, 10),
		"pp_TxnCurrency":       currency,
		"pp_TxnDateTime":       nowPKT.Format("20060102150405"),
		"pp_TxnExpiryDateTime": expiryPKT.Format("20060102150405"),
		"pp_BillReference":     billRef,
		"pp_Description":       desc,
		"pp_ReturnURL":         returnURL,
		"ppmpf_1":              "",
		"ppmpf_2":              "",
		"ppmpf_3":              "",
		"ppmpf_4":              "",
		"ppmpf_5":              "",
	}
	fields["pp_SecureHash"] = a.ComputeSecureHash(fields)

	return &InitiateResponse{
		Provider:  a.ProviderName(),
		TxnRefNo:  txnRef,
		ActionURL: a.baseURL + a.cardPath,
		Method:    http.MethodPost,
		Fields:    fields,
	}, nil
}

// VerifyCallback strictly verifies JazzCash HMAC-SHA256 pp_SecureHash (fail-closed) and normalizes status.
func (a *JazzCashAdapter) VerifyCallback(ctx context.Context, payload map[string]string) (*VerifiedCallback, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, ErrInvalidCallbackPayload
	}

	providedHex := strings.ToUpper(strings.TrimSpace(payload["pp_SecureHash"]))
	if providedHex == "" {
		return nil, ErrInvalidSignature
	}
	providedBytes, err := hex.DecodeString(providedHex)
	if err != nil || len(providedBytes) != sha256.Size {
		return nil, ErrInvalidSignature
	}

	expectedHex := a.ComputeSecureHash(payload)
	expectedBytes, _ := hex.DecodeString(expectedHex)
	if !hmac.Equal(providedBytes, expectedBytes) {
		return nil, ErrInvalidSignature
	}

	merchantID := strings.TrimSpace(payload["pp_MerchantID"])
	if merchantID != a.merchantID {
		return nil, ErrMerchantMismatch
	}

	txnRefNo := strings.TrimSpace(payload["pp_TxnRefNo"])
	if txnRefNo == "" {
		return nil, ErrInvalidCallbackPayload
	}

	amountPaisa, err := strconv.ParseInt(strings.TrimSpace(payload["pp_Amount"]), 10, 64)
	if err != nil || amountPaisa <= 0 {
		return nil, ErrInvalidCallbackPayload
	}

	respCode := strings.TrimSpace(payload["pp_ResponseCode"])
	if respCode == "" {
		return nil, ErrInvalidCallbackPayload
	}

	rrn := strings.TrimSpace(payload["pp_RetreivalReferenceNo"])
	if rrn == "" {
		rrn = strings.TrimSpace(payload["pp_RetrievalReferenceNo"])
	}

	return &VerifiedCallback{
		Provider:        a.ProviderName(),
		TxnRefNo:        txnRefNo,
		AmountPaisa:     amountPaisa,
		Status:          mapJazzCashResponseCode(respCode),
		ResponseCode:    respCode,
		ResponseMessage: strings.TrimSpace(payload["pp_ResponseMessage"]),
		GatewayRRN:      rrn,
	}, nil
}

// ComputeSecureHash calculates the canonical uppercase hex HMAC-SHA256 signature over sorted non-empty pp_*/ppmpf_* parameters.
func (a *JazzCashAdapter) ComputeSecureHash(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		if k == "pp_SecureHash" {
			continue
		}
		if !(strings.HasPrefix(k, "pp_") || strings.HasPrefix(k, "ppmpf_")) {
			continue
		}
		if strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteString(a.integritySalt)
	for _, k := range keys {
		b.WriteByte('&')
		b.WriteString(fields[k])
	}

	mac := hmac.New(sha256.New, []byte(a.integritySalt))
	mac.Write([]byte(b.String()))
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil)))
}

func mapJazzCashResponseCode(code string) GatewayStatus {
	switch code {
	case "000", "121":
		return GatewayStatusSuccess
	case "157":
		return GatewayStatusPending
	default:
		return GatewayStatusFailed
	}
}
