package services

import (
	"backendphotobooth/config"
	"backendphotobooth/models"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/skip2/go-qrcode"
)

// maxResponseBytes limits the response body size to prevent memory exhaustion.
const maxResponseBytes = 10 << 20 // 10 MB

type GoPayQRISService struct {
	config      *config.Config
	merchantID  string
	secretKey   string
	baseURL     string
	callbackURL string
	terminalID  string
	httpClient  *http.Client
}

// GoPayQRISRequest represents request to create QRIS
type GoPayQRISRequest struct {
	MerchantID    string  `json:"merchant_id"`
	TerminalID    string  `json:"terminal_id"`
	Amount        float64 `json:"amount"`
	Currency      string  `json:"currency"`
	OrderNumber   string  `json:"order_number"`
	CustomerName  string  `json:"customer_name"`
	CustomerPhone string  `json:"customer_phone"`
	CustomerEmail string  `json:"customer_email"`
	CallbackURL   string  `json:"callback_url"`
	ExpiryMinutes int     `json:"expiry_minutes"`
}

// GoPayQRISResponse represents response from GoPay
type GoPayQRISResponse struct {
	Success       bool    `json:"success"`
	TransactionID string  `json:"transaction_id"`
	QRISString    string  `json:"qris_string"`
	QRISImageURL  string  `json:"qris_image_url"`
	Amount        float64 `json:"amount"`
	ExpiresAt     string  `json:"expires_at"`
	Status        string  `json:"status"`
	Message       string  `json:"message"`
	ErrorCode     string  `json:"error_code"`
}

// GoPayCallbackData represents callback from GoPay
type GoPayCallbackData struct {
	TransactionID string  `json:"transaction_id"`
	OrderNumber   string  `json:"order_number"`
	Amount        float64 `json:"amount"`
	Status        string  `json:"status"` // success, failed, expired
	PaymentMethod string  `json:"payment_method"`
	PaidAt        string  `json:"paid_at"`
	CustomerName  string  `json:"customer_name"`
	Signature     string  `json:"signature"`
}

func NewGoPayQRISService(cfg *config.Config) *GoPayQRISService {
	terminalID := os.Getenv("GOPAY_TERMINAL_ID")
	if terminalID == "" {
		terminalID = "TERMINAL-001"
	}
	return &GoPayQRISService{
		config:      cfg,
		merchantID:  cfg.Payment.GoPayMerchantID,
		secretKey:   cfg.Payment.GoPaySecretKey,
		baseURL:     cfg.Payment.GoPayBaseURL,
		callbackURL: cfg.Payment.GoPayCallbackURL,
		terminalID:  terminalID,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 100,
				MaxConnsPerHost:     100,
				IdleConnTimeout:     90 * time.Second,
				TLSHandshakeTimeout: 10 * time.Second,
				ForceAttemptHTTP2:   true,
			},
		},
	}
}

// CreateQRIS creates a new QRIS payment
func (s *GoPayQRISService) CreateQRIS(order *models.Order, user *models.User) (*models.QRISPayment, error) {
	// Prepare request
	request := GoPayQRISRequest{
		MerchantID:    s.merchantID,
		TerminalID:    s.terminalID,
		Amount:        order.TotalAmount,
		Currency:      "IDR",
		OrderNumber:   order.OrderNumber,
		CustomerName:  user.Name,
		CustomerPhone: user.Phone,
		CustomerEmail: user.Email,
		CallbackURL:   s.callbackURL,
		ExpiryMinutes: 15, // QRIS expires in 15 minutes
	}

	// Generate signature
	signature := s.generateSignature(request)

	// Make API call to GoPay
	response, err := s.callGoPayAPI("/qris/create", request, signature)
	if err != nil {
		return nil, fmt.Errorf("failed to call GoPay API: %w", err)
	}

	var goPayResponse GoPayQRISResponse
	if err := json.Unmarshal(response, &goPayResponse); err != nil {
		return nil, fmt.Errorf("failed to parse GoPay response: %w", err)
	}

	if !goPayResponse.Success {
		return nil, fmt.Errorf("GoPay error: %s (code: %s)", goPayResponse.Message, goPayResponse.ErrorCode)
	}

	// Generate QR code image
	qrImageURL, err := s.generateQRCodeImage(goPayResponse.QRISString, order.OrderNumber)
	if err != nil {
		return nil, fmt.Errorf("failed to generate QR image: %w", err)
	}

	// Parse expiry time
	expiresAt, err := parseGoPayTime(goPayResponse.ExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("failed to parse GoPay expiry time: %w", err)
	}

	// Create QRIS payment record
	qrisPayment := &models.QRISPayment{
		OrderID:            order.ID,
		QRISString:         goPayResponse.QRISString,
		QRISImageURL:       qrImageURL,
		GoPayTransactionID: goPayResponse.TransactionID,
		GoPayMerchantID:    s.merchantID,
		GoPayTerminalID:    request.TerminalID,
		Amount:             order.TotalAmount,
		Currency:           "IDR",
		Status:             "pending",
		ExpiresAt:          expiresAt,
		CustomerName:       user.Name,
		CustomerPhone:      user.Phone,
		CustomerEmail:      user.Email,
		CallbackURL:        s.callbackURL,
		RawResponse:        string(response),
	}

	return qrisPayment, nil
}

// CheckPaymentStatus checks payment status from GoPay
func (s *GoPayQRISService) CheckPaymentStatus(transactionID string) (string, error) {
	request := map[string]string{
		"merchant_id":    s.merchantID,
		"transaction_id": transactionID,
	}

	signature := s.generateSignatureFromMap(request)

	response, err := s.callGoPayAPI("/qris/status", request, signature)
	if err != nil {
		return "", err
	}

	var statusResponse struct {
		Success bool   `json:"success"`
		Status  string `json:"status"`
		Message string `json:"message"`
	}

	if err := json.Unmarshal(response, &statusResponse); err != nil {
		return "", err
	}

	if !statusResponse.Success {
		return "", fmt.Errorf("failed to check status: %s", statusResponse.Message)
	}

	return statusResponse.Status, nil
}

// VerifyCallback verifies callback signature from GoPay.
// It returns false for nil service or nil callback to avoid panics.
func (s *GoPayQRISService) VerifyCallback(callback *GoPayCallbackData) bool {
	if s == nil {
		return false
	}
	if callback == nil {
		return false
	}

	// Generate expected signature
	data := fmt.Sprintf("%s|%s|%.2f|%s",
		callback.TransactionID,
		callback.OrderNumber,
		callback.Amount,
		callback.Status,
	)

	expectedSignature := s.generateHMAC(data)
	return expectedSignature == callback.Signature
}

// CancelQRIS cancels a QRIS payment
func (s *GoPayQRISService) CancelQRIS(transactionID string) error {
	request := map[string]string{
		"merchant_id":    s.merchantID,
		"transaction_id": transactionID,
	}

	signature := s.generateSignatureFromMap(request)

	response, err := s.callGoPayAPI("/qris/cancel", request, signature)
	if err != nil {
		return err
	}

	var cancelResponse struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}

	if err := json.Unmarshal(response, &cancelResponse); err != nil {
		return err
	}

	if !cancelResponse.Success {
		return fmt.Errorf("failed to cancel: %s", cancelResponse.Message)
	}

	return nil
}

// callGoPayAPI makes HTTP request to GoPay API using the shared http.Client.
func (s *GoPayQRISService) callGoPayAPI(endpoint string, payload interface{}, signature string) ([]byte, error) {
	if s == nil || s.httpClient == nil {
		return nil, fmt.Errorf("GoPay service or HTTP client is not initialized")
	}
	if endpoint == "" {
		return nil, fmt.Errorf("endpoint is required")
	}
	if s.baseURL == "" {
		return nil, fmt.Errorf("base URL is not configured")
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal payload: %w", err)
	}

	url := s.baseURL + endpoint
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(jsonData))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Signature", signature)
	req.Header.Set("X-Merchant-ID", s.merchantID)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GoPay API error (status %d): %s", resp.StatusCode, string(body))
	}

	return body, nil
}

// generateSignature generates signature for request
func (s *GoPayQRISService) generateSignature(request GoPayQRISRequest) string {
	data := fmt.Sprintf("%s|%s|%.2f|%s",
		request.MerchantID,
		request.OrderNumber,
		request.Amount,
		request.Currency,
	)
	return s.generateHMAC(data)
}

// generateSignatureFromMap generates signature from map
func (s *GoPayQRISService) generateSignatureFromMap(data map[string]string) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	str := ""
	for _, k := range keys {
		str += k + "=" + data[k] + "&"
	}
	return s.generateHMAC(str)
}

// generateHMAC generates HMAC-SHA256 signature
func (s *GoPayQRISService) generateHMAC(data string) string {
	h := hmac.New(sha256.New, []byte(s.secretKey))
	h.Write([]byte(data))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// generateQRCodeImage generates QR code image from QRIS string
func (s *GoPayQRISService) generateQRCodeImage(qrisString, orderNumber string) (string, error) {
	// Generate QR code
	qr, err := qrcode.New(qrisString, qrcode.Medium)
	if err != nil {
		return "", err
	}

	// Ensure directory exists
	if err := os.MkdirAll("./uploads/qris", 0755); err != nil {
		return "", err
	}

	// Save to file
	filename := fmt.Sprintf("qris-%s.png", orderNumber)
	filepath := fmt.Sprintf("./uploads/qris/%s", filename)

	if err := qr.WriteFile(256, filepath); err != nil {
		return "", err
	}

	return fmt.Sprintf("/uploads/qris/%s", filename), nil
}

// SimulatePayment simulates payment for testing (DEVELOPMENT ONLY)
func (s *GoPayQRISService) SimulatePayment(transactionID string) (*GoPayCallbackData, error) {
	// This is for testing only - DO NOT use in production
	return &GoPayCallbackData{
		TransactionID: transactionID,
		Status:        "success",
		PaidAt:        time.Now().Format(time.RFC3339),
	}, nil
}

// parseGoPayTime parses a timestamp returned by GoPay using multiple common
// formats. It returns an error for empty or unparseable values, and validates
// that the resulting time is not in the past (with 1 minute of clock skew).
func parseGoPayTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, fmt.Errorf("timestamp is empty")
	}

	formats := []string{
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05-07:00",
		"2006-01-02 15:04:05 -07:00",
		"2006-01-02 15:04:05 MST",
		time.RFC1123,
		time.RFC1123Z,
	}

	now := time.Now()
	skewThreshold := now.Add(-1 * time.Minute)

	for _, f := range formats {
		if t, err := time.Parse(f, value); err == nil {
			if t.Before(skewThreshold) {
				return time.Time{}, fmt.Errorf("timestamp %s is in the past", t.Format(time.RFC3339))
			}
			return t, nil
		}
	}

	// Try Unix timestamp (seconds or milliseconds)
	if sec, err := strconv.ParseInt(value, 10, 64); err == nil {
		var t time.Time
		if sec > 1e12 {
			t = time.Unix(sec/1000, (sec%1000)*1000000)
		} else {
			t = time.Unix(sec, 0)
		}
		if t.Before(skewThreshold) {
			return time.Time{}, fmt.Errorf("timestamp %s is in the past", t.Format(time.RFC3339))
		}
		return t, nil
	}

	return time.Time{}, fmt.Errorf("unable to parse timestamp %q", value)
}
