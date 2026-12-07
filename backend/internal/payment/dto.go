package payment

// InitiateTopUpRequest defines the JSON request for POST /api/payments/topup/initiate.
type InitiateTopUpRequest struct {
	AmountPaisa int64  `json:"amountPaisa"`
	Description string `json:"description,omitempty"`
}

// InitiateTopUpHTTPResponse returns the created top-up intent and signed gateway form POST metadata.
type InitiateTopUpHTTPResponse struct {
	IntentID    string            `json:"intentId"`
	Provider    string            `json:"provider"`
	TxnRefNo    string            `json:"txnRefNo"`
	AmountPaisa string            `json:"amountPaisa"`
	Currency    string            `json:"currency"`
	Status      string            `json:"status"`
	ActionURL   string            `json:"actionUrl"`
	Method      string            `json:"method"`
	Fields      map[string]string `json:"fields"`
}

// TopUpIntentDTO summarizes an authenticated user's payment top-up intent.
type TopUpIntentDTO struct {
	ID                  string  `json:"id"`
	Provider            string  `json:"provider"`
	TxnRefNo            string  `json:"txnRefNo"`
	AmountPaisa         string  `json:"amountPaisa"`
	Currency            string  `json:"currency"`
	Status              string  `json:"status"`
	GatewayRRN          *string `json:"gatewayRrn,omitempty"`
	ResponseCode        *string `json:"responseCode,omitempty"`
	ResponseMessage     *string `json:"responseMessage,omitempty"`
	WalletTransactionID *string `json:"walletTransactionId,omitempty"`
	CompletedAt         *string `json:"completedAt,omitempty"`
	CreatedAt           string  `json:"createdAt"`
}

// TopUpHistoryResponse represents GET /api/payments/topup/me.
type TopUpHistoryResponse struct {
	Intents []TopUpIntentDTO `json:"intents"`
}

// CallbackHTTPResponse represents POST /api/payments/jazzcash/callback.
type CallbackHTTPResponse struct {
	TxnRefNo            string  `json:"txnRefNo"`
	Status              string  `json:"status"`
	AmountPaisa         string  `json:"amountPaisa"`
	WalletTransactionID *string `json:"walletTransactionId,omitempty"`
	AlreadyCredited     bool    `json:"alreadyCredited"`
	Message             string  `json:"message"`
}

// ErrorResponse represents a standardized JSON error message.
type ErrorResponse struct {
	Error string `json:"error"`
}
