package services

import (
	"backendphotobooth/models"
	"fmt"
	"time"

	"gorm.io/gorm"
)

type PaymentService struct {
	db             *gorm.DB
	qrisService    *GoPayQRISService
	sessionService *SessionService
}

func NewPaymentService(db *gorm.DB, qris *GoPayQRISService, sessionService *SessionService) *PaymentService {
	return &PaymentService{
		db:             db,
		qrisService:    qris,
		sessionService: sessionService,
	}
}

func (s *PaymentService) CreateSubscriptionOrder(user *models.User, plan, billingPeriod, ip, userAgent string) (*models.Order, *models.QRISPayment, error) {
	if s.db == nil {
		return nil, nil, fmt.Errorf("database connection is not available")
	}
	if s.qrisService == nil {
		return nil, nil, fmt.Errorf("QRIS service is not initialized")
	}
	if user == nil || user.ID == 0 {
		return nil, nil, fmt.Errorf("valid user is required")
	}
	if plan == "" || billingPeriod == "" {
		return nil, nil, fmt.Errorf("plan and billing period are required")
	}

	pricing, err := calculateSubscriptionPrice(plan, billingPeriod)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid subscription pricing: %w", err)
	}

	var order models.Order
	var qrisPayment *models.QRISPayment

	// 1. Transaction for local state creation
	err = s.db.Transaction(func(tx *gorm.DB) error {
		startDate := time.Now()
		var endDate time.Time
		if billingPeriod == "monthly" {
			endDate = startDate.AddDate(0, 1, 0)
		} else {
			endDate = startDate.AddDate(1, 0, 0)
		}

		order = models.Order{
			UserID:           user.ID,
			OrderNumber:      models.GenerateOrderNumber(),
			Type:             "subscription",
			Status:           models.OrderStatusPending,
			Amount:           pricing["amount"],
			Currency:         "IDR",
			Tax:              pricing["tax"],
			TotalAmount:      pricing["total"],
			PaymentMethod:    "qris",
			PaymentProvider:  "gopay",
			SubscriptionPlan: plan,
			BillingPeriod:    billingPeriod,
			StartDate:        &startDate,
			EndDate:          &endDate,
		}

		if err := tx.Create(&order).Error; err != nil {
			return fmt.Errorf("failed to create order: %w", err)
		}

		qrisPayment = &models.QRISPayment{
			OrderID:       order.ID,
			Amount:        order.TotalAmount,
			Currency:      "IDR",
			Status:        "initiated", // Status INITIATED as per Phase 6
			CustomerName:  user.Name,
			CustomerEmail: user.Email,
			IPAddress:     ip,
			UserAgent:     userAgent,
		}

		if err := tx.Create(qrisPayment).Error; err != nil {
			return fmt.Errorf("failed to create payment record: %w", err)
		}

		return nil
	})

	if err != nil {
		return nil, nil, err
	}

	// 2. Call external GoPay QRIS (outside transaction to avoid long-held locks)
	updatedQRIS, err := s.qrisService.CreateQRIS(&order, user)
	if err != nil {
		// Record failure reason, capping length to avoid DB column overflow.
		failureReason := err.Error()
		const maxFailureReasonLen = 255
		if len(failureReason) > maxFailureReasonLen {
			failureReason = failureReason[:maxFailureReasonLen]
		}

		// Mark payment attempt as FAILED independently. This must survive even if
		// the order-status update fails, so we do not wrap both in a single
		// transaction.
		if dbErr := s.db.Model(qrisPayment).Update("status", "failed").Error; dbErr != nil {
			return nil, nil, fmt.Errorf("failed to create QRIS: %w; failed to update payment status: %v", err, dbErr)
		}

		// Mark order as failed. The error is explicitly checked so the order is
		// not left in pending state while the payment is failed.
		if dbErr := order.MarkAsFailed(s.db, failureReason); dbErr != nil {
			return nil, nil, fmt.Errorf("failed to create QRIS: %w; failed to update order status: %v", err, dbErr)
		}

		return nil, nil, fmt.Errorf("failed to create QRIS: %w", err)
	}

	// 3. Update local state with external transaction details
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(qrisPayment).Updates(map[string]interface{}{
			"QRISString":         updatedQRIS.QRISString,
			"QRISImageURL":       updatedQRIS.QRISImageURL,
			"GoPayTransactionID": updatedQRIS.GoPayTransactionID,
			"GoPayMerchantID":    updatedQRIS.GoPayMerchantID,
			"GoPayTerminalID":    updatedQRIS.GoPayTerminalID,
			"Status":             "pending", // WAITING_PAYMENT
			"ExpiresAt":          updatedQRIS.ExpiresAt,
			"RawResponse":        updatedQRIS.RawResponse,
		}).Error; err != nil {
			return fmt.Errorf("failed to update payment record with gopay info: %w", err)
		}

		if err := tx.Model(&order).Update("payment_id", updatedQRIS.GoPayTransactionID).Error; err != nil {
			return fmt.Errorf("failed to update order with payment ID: %w", err)
		}
		return nil
	})

	if err != nil {
		return nil, nil, err
	}

	order.PaymentID = updatedQRIS.GoPayTransactionID
	return &order, qrisPayment, nil
}

func calculateSubscriptionPrice(plan, period string) (map[string]float64, error) {
	prices := map[string]map[string]float64{
		"basic": {
			"monthly": 49000,
			"yearly":  490000,
		},
		"premium": {
			"monthly": 99000,
			"yearly":  990000,
		},
	}

	planPrices, ok := prices[plan]
	if !ok {
		return nil, fmt.Errorf("invalid subscription plan: %s", plan)
	}
	amount, ok := planPrices[period]
	if !ok {
		return nil, fmt.Errorf("invalid billing period: %s", period)
	}

	tax := amount * 0.11 // 11% PPN
	total := amount + tax

	return map[string]float64{
		"amount": amount,
		"tax":    tax,
		"total":  total,
	}, nil
}
