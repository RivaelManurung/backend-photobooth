package handlers

import (
	"backendphotobooth/config"
	"backendphotobooth/database"
	"backendphotobooth/middleware"
	"backendphotobooth/models"
	"backendphotobooth/services"
	"backendphotobooth/utils"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type GoPayHandler struct {
	config         *config.Config
	qrisService    *services.GoPayQRISService
	paymentService *services.PaymentService
	wsHub          *services.Hub
}

func NewGoPayHandler(cfg *config.Config, qrisService *services.GoPayQRISService, paymentService *services.PaymentService, wsHub *services.Hub) *GoPayHandler {
	return &GoPayHandler{
		config:         cfg,
		qrisService:    qrisService,
		paymentService: paymentService,
		wsHub:          wsHub,
	}
}

// CreateQRISPayment creates a QRIS payment for an order
func (h *GoPayHandler) CreateQRISPayment(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	var req struct {
		Plan          string `json:"plan" binding:"required"`           // basic, premium
		BillingPeriod string `json:"billing_period" binding:"required"` // monthly, yearly
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Create QRIS payment via service (Transaction-safe)
	order, qrisPayment, err := h.paymentService.CreateSubscriptionOrder(user, req.Plan, req.BillingPeriod, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		utils.InternalError(c, "Failed to process payment", err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"order":        order,
		"qris_payment": qrisPayment,
		"message":      "Scan QR code to complete payment",
	})
}

// GetQRISPayment gets QRIS payment details
func (h *GoPayHandler) GetQRISPayment(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	orderID := c.Param("order_id")

	// Get order
	var order models.Order
	if err := database.DB.Where("id = ? AND user_id = ?", orderID, user.ID).First(&order).Error; err != nil {
		utils.NotFound(c, "Order not found")
		return
	}

	// Get QRIS payment
	oid, err := strconv.ParseUint(orderID, 10, 64)
	if err != nil {
		utils.BadRequest(c, "Invalid order ID")
		return
	}
	qrisPayment, err := models.GetQRISPaymentByOrderID(database.DB, uint(oid))
	if err != nil {
		utils.NotFound(c, "QRIS payment not found")
		return
	}

	// Check if expired
	if qrisPayment.IsExpired() && qrisPayment.Status == "pending" {
		_ = qrisPayment.MarkAsExpired(database.DB)
	}

	c.JSON(http.StatusOK, gin.H{
		"order":        order,
		"qris_payment": qrisPayment,
	})
}

// CheckQRISStatus checks QRIS payment status
func (h *GoPayHandler) CheckQRISStatus(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	orderID := c.Param("order_id")

	// Get order
	var order models.Order
	if err := database.DB.Where("id = ? AND user_id = ?", orderID, user.ID).First(&order).Error; err != nil {
		utils.NotFound(c, "Order not found")
		return
	}

	// Get QRIS payment
	oid, err := strconv.ParseUint(orderID, 10, 64)
	if err != nil {
		utils.BadRequest(c, "Invalid order ID")
		return
	}
	qrisPayment, err := models.GetQRISPaymentByOrderID(database.DB, uint(oid))
	if err != nil {
		utils.NotFound(c, "QRIS payment not found")
		return
	}

	// Check status from GoPay
	status, err := h.qrisService.CheckPaymentStatus(qrisPayment.GoPayTransactionID)
	if err != nil {
		utils.InternalError(c, "Failed to check status", err)
		return
	}

	// Update status if changed
	if status == "paid" && qrisPayment.Status != "paid" {
		_ = qrisPayment.MarkAsPaid(database.DB, qrisPayment.GoPayTransactionID)
		_ = order.MarkAsPaid(database.DB)

		// Update user subscription
		user.SubscriptionPlan = order.SubscriptionPlan
		user.SubscriptionEnd = order.EndDate
		database.DB.Save(user)

		// Send WebSocket notification
		if h.wsHub != nil {
			h.wsHub.BroadcastToUser(user.ID, "payment_success", map[string]interface{}{
				"order_id":     order.ID,
				"order_number": order.OrderNumber,
				"plan":         order.SubscriptionPlan,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"order_id": order.ID,
		"status":   status,
		"paid":     status == "paid",
	})
}

// GoPayCallback handles callback from GoPay
func (h *GoPayHandler) GoPayCallback(c *gin.Context) {
	var callback services.GoPayCallbackData
	if err := c.ShouldBindJSON(&callback); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Verify signature
	if !h.qrisService.VerifyCallback(&callback) {
		utils.Unauthorized(c, "Invalid signature")
		return
	}

	// Get QRIS payment
	qrisPayment, err := models.GetQRISPaymentByGoPayID(database.DB, callback.TransactionID)
	if err != nil {
		utils.NotFound(c, "Payment not found")
		return
	}

	// Get order
	var order models.Order
	if err := database.DB.First(&order, qrisPayment.OrderID).Error; err != nil {
		utils.NotFound(c, "Order not found")
		return
	}

	// Process based on status
	switch callback.Status {
	case "success":
		// Mark as paid
		_ = qrisPayment.MarkAsPaid(database.DB, callback.TransactionID)
		_ = order.MarkAsPaid(database.DB)

		// Update user subscription
		var user models.User
		if err := database.DB.First(&user, order.UserID).Error; err == nil {
			user.SubscriptionPlan = order.SubscriptionPlan
			user.SubscriptionEnd = order.EndDate
			database.DB.Save(&user)

			// Send WebSocket notification
			if h.wsHub != nil {
				h.wsHub.BroadcastToUser(user.ID, "payment_success", map[string]interface{}{
					"order_id":     order.ID,
					"order_number": order.OrderNumber,
					"plan":         order.SubscriptionPlan,
				})
			}
		}

	case "failed":
		_ = order.MarkAsFailed(database.DB, "Payment failed")

	case "expired":
		_ = qrisPayment.MarkAsExpired(database.DB)
		_ = order.MarkAsFailed(database.DB, "Payment expired")
	}

	c.JSON(http.StatusOK, gin.H{"received": true})
}

// CancelQRISPayment cancels a QRIS payment
func (h *GoPayHandler) CancelQRISPayment(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	orderID := c.Param("order_id")

	// Get order
	var order models.Order
	if err := database.DB.Where("id = ? AND user_id = ?", orderID, user.ID).First(&order).Error; err != nil {
		utils.NotFound(c, "Order not found")
		return
	}

	if order.Status != models.OrderStatusPending && order.Status != "pending" {
		utils.BadRequest(c, "Cannot cancel this order")
		return
	}

	// Get QRIS payment
	oid, err := strconv.ParseUint(orderID, 10, 64)
	if err != nil {
		utils.BadRequest(c, "Invalid order ID")
		return
	}
	qrisPayment, err := models.GetQRISPaymentByOrderID(database.DB, uint(oid))
	if err != nil {
		utils.NotFound(c, "QRIS payment not found")
		return
	}

	// Cancel in GoPay
	if err := h.qrisService.CancelQRIS(qrisPayment.GoPayTransactionID); err != nil {
		utils.InternalError(c, "Failed to cancel payment", err)
		return
	}

	// Update status
	_ = qrisPayment.MarkAsCancelled(database.DB)
	order.Status = models.OrderStatusCancelled
	database.DB.Save(&order)

	c.JSON(http.StatusOK, gin.H{"message": "Payment cancelled successfully"})
}
