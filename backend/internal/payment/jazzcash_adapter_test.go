package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"giki-sports-backend/internal/config"
)

func testJazzCashConfig() config.JazzCashConfig {
	return config.JazzCashConfig{
		MerchantID:    "MC_GIKI_TEST",
		Password:      "secret_pass_123",
		IntegritySalt: "salt_key_xyz",
		BaseURL:       "https://sandbox.jazzcash.com.pk",
		CardPath:      "/CustomerPortal/transactionmanagement/merchantform",
		ReturnURL:     "http://localhost:5173/wallet",
	}
}

func TestNewJazzCashAdapter_ConfigValidation(t *testing.T) {
	cfg := testJazzCashConfig()
	cfg.IntegritySalt = ""
	if _, err := NewJazzCashAdapter(cfg); !errors.Is(err, ErrInvalidGatewayConfig) {
		t.Fatalf("expected ErrInvalidGatewayConfig when IntegritySalt is empty, got %v", err)
	}
}

func TestJazzCashAdapter_InitiateTopUp_SignsCanonicalPKT(t *testing.T) {
	adapter, err := NewJazzCashAdapter(testJazzCashConfig())
	if err != nil {
		t.Fatalf("NewJazzCashAdapter failed: %v", err)
	}
	// Fixed UTC time -> 2026-04-02 10:00:00 UTC == 2026-04-02 15:00:00 PKT
	fixedUTC := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)
	adapter.nowFn = func() time.Time { return fixedUTC }

	if adapter.ProviderName() != "jazzcash" {
		t.Fatalf("expected provider 'jazzcash', got %q", adapter.ProviderName())
	}

	res, err := adapter.InitiateTopUp(context.Background(), InitiateRequest{
		TxnRefNo:    "T260402150000ABC123",
		AmountPaisa: 150000,
		Description: "Padel Topup",
	})
	if err != nil {
		t.Fatalf("InitiateTopUp failed: %v", err)
	}

	if res.Method != http.MethodPost {
		t.Errorf("expected POST method, got %q", res.Method)
	}
	if res.ActionURL != "https://sandbox.jazzcash.com.pk/CustomerPortal/transactionmanagement/merchantform" {
		t.Errorf("unexpected ActionURL: %q", res.ActionURL)
	}
	if res.Fields["pp_TxnDateTime"] != "20260402150000" {
		t.Errorf("expected PKT timestamp 20260402150000, got %q", res.Fields["pp_TxnDateTime"])
	}
	if res.Fields["pp_TxnExpiryDateTime"] != "20260402151500" {
		t.Errorf("expected PKT expiry 20260402151500, got %q", res.Fields["pp_TxnExpiryDateTime"])
	}
	if res.Fields["pp_Amount"] != "150000" {
		t.Errorf("expected pp_Amount '150000', got %q", res.Fields["pp_Amount"])
	}

	// Independently verify HMAC-SHA256 formula: salt + "&" + non-empty sorted pp_* values (excluding ppmpf_* which are blank)
	expectedJoin := strings.Join([]string{
		"salt_key_xyz",
		"150000",                    // pp_Amount
		"T260402150000ABC123",       // pp_BillReference
		"Padel Topup",               // pp_Description
		"EN",                        // pp_Language
		"MC_GIKI_TEST",              // pp_MerchantID
		"secret_pass_123",           // pp_Password
		"http://localhost:5173/wallet", // pp_ReturnURL
		"PKR",                       // pp_TxnCurrency
		"20260402150000",            // pp_TxnDateTime
		"20260402151500",            // pp_TxnExpiryDateTime
		"T260402150000ABC123",       // pp_TxnRefNo
		"MPAY",                      // pp_TxnType
		"1.1",                       // pp_Version
	}, "&")
	mac := hmac.New(sha256.New, []byte("salt_key_xyz"))
	mac.Write([]byte(expectedJoin))
	expectedHex := strings.ToUpper(hex.EncodeToString(mac.Sum(nil)))

	if res.Fields["pp_SecureHash"] != expectedHex {
		t.Fatalf("pp_SecureHash mismatch:\ngot:  %s\nwant: %s", res.Fields["pp_SecureHash"], expectedHex)
	}
}

func TestJazzCashAdapter_VerifyCallback_ContractsAndFailClosed(t *testing.T) {
	adapter, err := NewJazzCashAdapter(testJazzCashConfig())
	if err != nil {
		t.Fatalf("NewJazzCashAdapter failed: %v", err)
	}

	makeSignedPayload := func(overrides map[string]string) map[string]string {
		p := map[string]string{
			"pp_MerchantID":           "MC_GIKI_TEST",
			"pp_TxnRefNo":             "T260402150000ABC123",
			"pp_Amount":               "50000",
			"pp_TxnCurrency":          "PKR",
			"pp_ResponseCode":         "000",
			"pp_ResponseMessage":      "Thank you for Using JazzCash",
			"pp_RetreivalReferenceNo": "RRN-998877",
			"ppmpf_1":                 "extra",
		}
		for k, v := range overrides {
			p[k] = v
		}
		p["pp_SecureHash"] = adapter.ComputeSecureHash(p)
		return p
	}

	t.Run("valid response code 000 maps to success", func(t *testing.T) {
		verified, err := adapter.VerifyCallback(context.Background(), makeSignedPayload(nil))
		if err != nil {
			t.Fatalf("expected valid callback, got error: %v", err)
		}
		if verified.Status != GatewayStatusSuccess || verified.AmountPaisa != 50000 || verified.GatewayRRN != "RRN-998877" {
			t.Fatalf("unexpected verified callback: %+v", verified)
		}
	})

	t.Run("valid response code 121 maps to success", func(t *testing.T) {
		verified, err := adapter.VerifyCallback(context.Background(), makeSignedPayload(map[string]string{
			"pp_ResponseCode": "121",
		}))
		if err != nil {
			t.Fatalf("expected valid callback, got error: %v", err)
		}
		if verified.Status != GatewayStatusSuccess {
			t.Fatalf("expected GatewayStatusSuccess for code 121, got %s", verified.Status)
		}
	})

	t.Run("valid response code 157 maps to pending", func(t *testing.T) {
		verified, err := adapter.VerifyCallback(context.Background(), makeSignedPayload(map[string]string{
			"pp_ResponseCode": "157",
		}))
		if err != nil || verified.Status != GatewayStatusPending {
			t.Fatalf("expected pending status, got verified=%+v err=%v", verified, err)
		}
	})

	t.Run("gateway decline codes map to failed", func(t *testing.T) {
		for _, code := range []string{"004", "024", "116", "410", "999"} {
			verified, err := adapter.VerifyCallback(context.Background(), makeSignedPayload(map[string]string{
				"pp_ResponseCode": code,
			}))
			if err != nil || verified.Status != GatewayStatusFailed {
				t.Fatalf("code %s should map to FAILED, got verified=%+v err=%v", code, verified, err)
			}
		}
	})

	t.Run("missing pp_SecureHash fails closed with ErrInvalidSignature", func(t *testing.T) {
		p := makeSignedPayload(nil)
		delete(p, "pp_SecureHash")
		if _, err := adapter.VerifyCallback(context.Background(), p); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
	})

	t.Run("tampered amount invalidates HMAC", func(t *testing.T) {
		p := makeSignedPayload(nil)
		p["pp_Amount"] = "99999900"
		if _, err := adapter.VerifyCallback(context.Background(), p); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature on amount tampering, got %v", err)
		}
	})

	t.Run("forged signature fails closed", func(t *testing.T) {
		p := makeSignedPayload(nil)
		p["pp_SecureHash"] = strings.Repeat("A", 64)
		if _, err := adapter.VerifyCallback(context.Background(), p); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature on forged hash, got %v", err)
		}
	})

	t.Run("merchant mismatch returns ErrMerchantMismatch", func(t *testing.T) {
		p := makeSignedPayload(map[string]string{
			"pp_MerchantID": "MC_WRONG_MERCHANT",
		})
		if _, err := adapter.VerifyCallback(context.Background(), p); !errors.Is(err, ErrMerchantMismatch) {
			t.Fatalf("expected ErrMerchantMismatch, got %v", err)
		}
	})

	t.Run("non-positive amount returns ErrInvalidCallbackPayload", func(t *testing.T) {
		p := makeSignedPayload(map[string]string{
			"pp_Amount": "0",
		})
		if _, err := adapter.VerifyCallback(context.Background(), p); !errors.Is(err, ErrInvalidCallbackPayload) {
			t.Fatalf("expected ErrInvalidCallbackPayload, got %v", err)
		}
	})
}
