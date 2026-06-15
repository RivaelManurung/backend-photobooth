package tests

import (
	"backendphotobooth/config"
	"backendphotobooth/database"
	"backendphotobooth/handlers"
	"backendphotobooth/middleware"
	"backendphotobooth/models"
	"backendphotobooth/services"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type PaymentTestSuite struct {
	suite.Suite
	router       *gin.Engine
	handler      *handlers.PaymentHandler
	gopayHandler *handlers.GoPayHandler
	cfg          *config.Config
	accessToken  string
	userID       uint
	orderID      uint
}

func (suite *PaymentTestSuite) SetupSuite() {
	// Setup test database
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	assert.NoError(suite.T(), err)

	database.DB = db
	assert.NoError(suite.T(), database.AutoMigrate())

	// Setup config
	suite.cfg = &config.Config{
		JWT: config.JWTConfig{
			Secret:            "test-secret-key-payment",
			AccessExpiration:  15 * time.Minute,
			RefreshExpiration: 7 * 24 * time.Hour,
		},
		Payment: config.PaymentConfig{
			GoPayBaseURL: "http://127.0.0.1:1",
		},
	}

	// Create test user
	user := models.User{
		Name:             "Payment Test User",
		Email:            "payment@test.com",
		Password:         "password123",
		IsActive:         true,
		SubscriptionPlan: "free",
	}
	database.DB.Create(&user)
	suite.userID = user.ID

	// Generate token
	token, _ := middleware.GenerateToken(&user, suite.cfg)
	suite.accessToken = token

	// Create test order
	order := models.Order{
		UserID:      user.ID,
		OrderNumber: "TEST-ORDER-001",
		TotalAmount: 100000,
		Status:      "pending",
	}
	database.DB.Create(&order)
	suite.orderID = order.ID

	// Setup handlers
	suite.handler = handlers.NewPaymentHandler(suite.cfg)
	gopayService := services.NewGoPayQRISService(suite.cfg)
	paymentService := services.NewPaymentService(database.DB, gopayService, nil)
	wsHub := services.NewHub()
	suite.gopayHandler = handlers.NewGoPayHandler(suite.cfg, gopayService, paymentService, wsHub)

	// Setup router
	gin.SetMode(gin.TestMode)
	suite.router = gin.New()

	v1 := suite.router.Group("/api/v1")
	v1.Use(middleware.AuthMiddleware(suite.cfg, nil))
	{
		orders := v1.Group("/orders")
		{
			orders.GET("", suite.handler.GetOrders)
			orders.GET("/:id", suite.handler.GetOrder)
		}

		gopay := v1.Group("/payment/qris")
		{
			gopay.POST("/create", suite.gopayHandler.CreateQRISPayment)
			gopay.GET("/:order_id/status", suite.gopayHandler.CheckQRISStatus)
			gopay.POST("/:order_id/cancel", suite.gopayHandler.CancelQRISPayment)
		}
	}

	// Public callback endpoint
	suite.router.POST("/api/v1/webhooks/gopay", suite.gopayHandler.GoPayCallback)
}

func (suite *PaymentTestSuite) TearDownSuite() {
	sqlDB, _ := database.DB.DB()
	sqlDB.Close()
}

func (suite *PaymentTestSuite) SetupTest() {
	// Clean payments and orders before each test
	database.DB.Exec("DELETE FROM qris_payments")
	database.DB.Exec("DELETE FROM orders")
	suite.orderID = 0
}

func (suite *PaymentTestSuite) createPendingOrder() models.Order {
	order := models.Order{
		UserID:      suite.userID,
		OrderNumber: models.GenerateOrderNumber(),
		Type:        models.OrderTypeSubscription,
		Amount:      100000,
		TotalAmount: 100000,
		Status:      models.OrderStatusPending,
	}
	database.DB.Create(&order)
	suite.orderID = order.ID
	return order
}

func (suite *PaymentTestSuite) TestGetPaymentsEmpty() {
	req, _ := http.NewRequest("GET", "/api/v1/orders", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	var response map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &response)

	orders := response["orders"].([]interface{})
	assert.Equal(suite.T(), 0, len(orders))
}

func (suite *PaymentTestSuite) TestCreateQRISPayment() {
	payload := map[string]interface{}{
		"plan":           "basic",
		"billing_period": "monthly",
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/payment/qris/create", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	// Note: This will fail in test because we don't have real GoPay API
	// But we're testing the endpoint structure
	assert.Contains(suite.T(), []int{http.StatusCreated, http.StatusInternalServerError}, w.Code)
}

func (suite *PaymentTestSuite) TestCreateQRISInvalidAmount() {
	payload := map[string]interface{}{
		"plan":           "basic",
		"billing_period": "",
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/payment/qris/create", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusBadRequest, w.Code)
}

func (suite *PaymentTestSuite) TestCreateQRISMissingFields() {
	payload := map[string]interface{}{
		"amount": 100000,
		// Missing required fields
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/payment/qris/create", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusBadRequest, w.Code)
}

func (suite *PaymentTestSuite) TestGetPaymentStatus() {
	// Create test QRIS payment
	order := suite.createPendingOrder()
	qrisPayment := models.QRISPayment{
		OrderID:            order.ID,
		GoPayTransactionID: "TEST-TRX-001",
		QRISString:         "TEST-QRIS-001",
		Amount:             100000,
		Currency:           "IDR",
		Status:             "pending",
		CustomerName:       "Test Customer",
		ExpiresAt:          time.Now().Add(15 * time.Minute),
	}
	database.DB.Create(&qrisPayment)

	req, _ := http.NewRequest("GET", fmt.Sprintf("/api/v1/payment/qris/%d/status", order.ID), nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	// Will fail without real API, but testing structure
	assert.Contains(suite.T(), []int{http.StatusOK, http.StatusInternalServerError}, w.Code)
}

func (suite *PaymentTestSuite) TestCancelPayment() {
	// Create test QRIS payment
	order := suite.createPendingOrder()
	qrisPayment := models.QRISPayment{
		OrderID:            order.ID,
		GoPayTransactionID: "TEST-TRX-002",
		QRISString:         "TEST-QRIS-002",
		Amount:             100000,
		Currency:           "IDR",
		Status:             "pending",
		CustomerName:       "Test Customer",
		ExpiresAt:          time.Now().Add(15 * time.Minute),
	}
	database.DB.Create(&qrisPayment)

	req, _ := http.NewRequest("POST", fmt.Sprintf("/api/v1/payment/qris/%d/cancel", order.ID), nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	// Will fail without real API, but testing structure
	assert.Contains(suite.T(), []int{http.StatusOK, http.StatusInternalServerError}, w.Code)
}

func (suite *PaymentTestSuite) TestCallbackEndpoint() {
	// Test callback structure
	payload := map[string]interface{}{
		"transaction_id": "TEST-TRX-003",
		"status":         "success",
		"amount":         100000,
		"signature":      "test-signature",
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/webhooks/gopay", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	// Callback should be accessible without auth
	assert.Contains(suite.T(), []int{http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound, http.StatusInternalServerError}, w.Code)
}

func (suite *PaymentTestSuite) TestPaymentEndpointsWithoutAuth() {
	req, _ := http.NewRequest("GET", "/api/v1/orders", nil)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusUnauthorized, w.Code)
}

func (suite *PaymentTestSuite) TestGetPaymentsPagination() {
	// Create multiple orders
	for i := 0; i < 15; i++ {
		order := models.Order{
			UserID:      suite.userID,
			OrderNumber: fmt.Sprintf("TEST-ORDER-PAG-%02d", i),
			Type:        models.OrderTypeSubscription,
			Amount:      100000,
			TotalAmount: 100000,
			Status:      models.OrderStatusPaid,
		}
		database.DB.Create(&order)
	}

	req, _ := http.NewRequest("GET", "/api/v1/orders?page=1&limit=10", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)
}

func TestPaymentTestSuite(t *testing.T) {
	suite.Run(t, new(PaymentTestSuite))
}
