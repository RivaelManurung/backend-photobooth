package main

import (
	"backendphotobooth/config"
	"backendphotobooth/database"
	"backendphotobooth/models"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"
)

const (
	adminEmail = "admin@photobooth.test"
	userEmail  = "user@photobooth.test"
)

func main() {
	cfg := config.LoadConfig()
	if err := database.InitDatabase(cfg); err != nil {
		log.Fatal("failed to connect to database:", err)
	}

	if err := Seed(database.DB); err != nil {
		log.Fatal("failed to seed database:", err)
	}

	log.Println("database seeding completed")
	log.Println("dummy admin: admin@photobooth.test / AdminPass123!")
	log.Println("dummy user: user@photobooth.test / UserPass123!")
}

func Seed(db *gorm.DB) error {
	now := time.Now().UTC()

	admin, err := upsertUser(db, models.User{
		Name:             "Seed Admin",
		Email:            adminEmail,
		Password:         "AdminPass123!",
		Phone:            "+620000000001",
		Role:             "admin",
		IsActive:         true,
		IsEmailVerified:  true,
		SubscriptionPlan: "premium",
		SubscriptionEnd:  ptrTime(now.AddDate(1, 0, 0)),
	})
	if err != nil {
		return err
	}

	user, err := upsertUser(db, models.User{
		Name:             "Seed User",
		Email:            userEmail,
		Password:         "UserPass123!",
		Phone:            "+620000000002",
		Role:             "user",
		IsActive:         true,
		IsEmailVerified:  true,
		SubscriptionPlan: "basic",
		SubscriptionEnd:  ptrTime(now.AddDate(0, 1, 0)),
	})
	if err != nil {
		return err
	}

	templates, err := seedTemplates(db)
	if err != nil {
		return err
	}
	if err := seedPromos(db, now); err != nil {
		return err
	}
	session, err := seedSession(db, user.ID, templates[0].ID, now)
	if err != nil {
		return err
	}
	photo, err := seedPhoto(db, user.ID, templates[0].ID, session.SessionID, now)
	if err != nil {
		return err
	}
	order, err := seedOrder(db, user.ID, now)
	if err != nil {
		return err
	}
	if err := seedQRISPayment(db, order.ID, user, now); err != nil {
		return err
	}
	if err := seedAnalytics(db, user.ID, templates[0].ID, photo.ID, order.ID, now); err != nil {
		return err
	}
	if err := seedAuditLogs(db, admin.ID, user.ID, now); err != nil {
		return err
	}

	return nil
}

func upsertUser(db *gorm.DB, seed models.User) (*models.User, error) {
	var user models.User
	err := db.Where("email = ?", seed.Email).First(&user).Error
	if err == gorm.ErrRecordNotFound {
		if err := db.Create(&seed).Error; err != nil {
			return nil, err
		}
		return &seed, nil
	}
	if err != nil {
		return nil, err
	}

	updates := map[string]interface{}{
		"name":              seed.Name,
		"phone":             seed.Phone,
		"role":              seed.Role,
		"is_active":         seed.IsActive,
		"is_email_verified": seed.IsEmailVerified,
		"subscription_plan": seed.SubscriptionPlan,
		"subscription_end":  seed.SubscriptionEnd,
	}
	if err := db.Model(&user).Updates(updates).Error; err != nil {
		return nil, err
	}
	return &user, db.Where("email = ?", seed.Email).First(&user).Error
}

func seedTemplates(db *gorm.DB) ([]models.Template, error) {
	seeds := []models.Template{
		templateSeed("Classic White", "classic-white", "classic", "strip", 4, "portrait", false, "free", true, "#ffffff", "#2d3436"),
		templateSeed("Charcoal Matte", "charcoal-matte", "modern", "strip", 4, "portrait", false, "free", true, "#2d3436", "#ffffff"),
		templateSeed("Vintage Film", "vintage-film", "vintage", "strip", 4, "portrait", true, "basic", true, "#111111", "#ffffff"),
		templateSeed("Birthday Party", "birthday-party", "party", "collage", 4, "portrait", true, "premium", true, "#fff3cd", "#d35400"),
		templateSeed("Green Picnic", "green-picnic", "nature", "grid", 3, "landscape", true, "premium", false, "#e3f2fd", "#2e7d32"),
		templateSeed("Minimal Portrait", "minimal-portrait", "classic", "single", 1, "portrait", false, "free", false, "#f8f9fa", "#111111"),
	}

	out := make([]models.Template, 0, len(seeds))
	for _, seed := range seeds {
		var tpl models.Template
		err := db.Where("slug = ?", seed.Slug).First(&tpl).Error
		if err == gorm.ErrRecordNotFound {
			if err := db.Create(&seed).Error; err != nil {
				return nil, err
			}
			out = append(out, seed)
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := db.Model(&tpl).Updates(templateUpdates(seed)).Error; err != nil {
			return nil, err
		}
		out = append(out, tpl)
	}
	return out, nil
}

func templateSeed(name, slug, category, layout string, count int, orientation string, premium bool, plan string, featured bool, bg string, text string) models.Template {
	return models.Template{
		Name:            name,
		Slug:            slug,
		Description:     fmt.Sprintf("%s seed template", name),
		Category:        category,
		BackgroundColor: bg,
		TextColor:       text,
		LayoutType:      layout,
		PhotoCount:      count,
		Orientation:     orientation,
		Width:           1200,
		Height:          1800,
		DPI:             300,
		AllowFilters:    true,
		AllowTextEdit:   true,
		AllowStickers:   true,
		IsPremium:       premium,
		IsActive:        true,
		IsFeatured:      featured,
		RequiredPlan:    plan,
		Tags:            category + ",seed,photobooth",
		PhotoZones:      `[{"index":0,"x":80,"y":120,"width":500,"height":360,"rotation":0,"z_index":1}]`,
		TextElements:    `[]`,
	}
}

func templateUpdates(t models.Template) map[string]interface{} {
	return map[string]interface{}{
		"name":             t.Name,
		"description":      t.Description,
		"category":         t.Category,
		"background_color": t.BackgroundColor,
		"text_color":       t.TextColor,
		"layout_type":      t.LayoutType,
		"photo_count":      t.PhotoCount,
		"orientation":      t.Orientation,
		"width":            t.Width,
		"height":           t.Height,
		"dpi":              t.DPI,
		"allow_filters":    t.AllowFilters,
		"allow_text_edit":  t.AllowTextEdit,
		"allow_stickers":   t.AllowStickers,
		"is_premium":       t.IsPremium,
		"is_active":        t.IsActive,
		"is_featured":      t.IsFeatured,
		"required_plan":    t.RequiredPlan,
		"tags":             t.Tags,
		"photo_zones":      t.PhotoZones,
		"text_elements":    t.TextElements,
	}
}

func seedPromos(db *gorm.DB, now time.Time) error {
	seeds := []models.PromoCode{
		{Code: "WELCOME10", Description: "Welcome 10 percent discount", Type: "percentage", DiscountPercent: 10, MaxDiscount: 50000, MinPurchase: 0, MaxUses: 100, MaxUsesPerUser: 1, IsActive: true, StartsAt: now.AddDate(0, -1, 0), ExpiresAt: now.AddDate(0, 6, 0), ApplicablePlans: "basic,premium"},
		{Code: "FIRST50", Description: "First order fixed discount", Type: "fixed", DiscountAmount: 50000, MinPurchase: 100000, MaxUses: 50, MaxUsesPerUser: 1, FirstTimeOnly: true, IsActive: true, StartsAt: now.AddDate(0, -1, 0), ExpiresAt: now.AddDate(0, 3, 0), ApplicablePlans: "premium"},
		{Code: "YEARLY20", Description: "Yearly premium discount", Type: "percentage", DiscountPercent: 20, MaxDiscount: 200000, MinPurchase: 0, MaxUses: 0, MaxUsesPerUser: 0, IsActive: true, StartsAt: now.AddDate(0, -1, 0), ExpiresAt: now.AddDate(1, 0, 0), ApplicablePlans: "premium"},
	}

	for _, seed := range seeds {
		var promo models.PromoCode
		err := db.Where("code = ?", seed.Code).First(&promo).Error
		if err == gorm.ErrRecordNotFound {
			if err := db.Create(&seed).Error; err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := db.Model(&promo).Updates(map[string]interface{}{
			"description":       seed.Description,
			"type":              seed.Type,
			"discount_percent":  seed.DiscountPercent,
			"discount_amount":   seed.DiscountAmount,
			"max_discount":      seed.MaxDiscount,
			"min_purchase":      seed.MinPurchase,
			"max_uses":          seed.MaxUses,
			"max_uses_per_user": seed.MaxUsesPerUser,
			"starts_at":         seed.StartsAt,
			"expires_at":        seed.ExpiresAt,
			"is_active":         seed.IsActive,
			"applicable_plans":  seed.ApplicablePlans,
			"first_time_only":   seed.FirstTimeOnly,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func seedSession(db *gorm.DB, userID uint, templateID uint, now time.Time) (*models.Session, error) {
	session := models.Session{
		SessionID:   "seed-session-basic",
		Token:       "seed-session-token-basic",
		UserID:      &userID,
		EventName:   "Seed Launch Event",
		EventType:   "corporate",
		Location:    "Jakarta",
		TemplateID:  templateID,
		LayoutCount: 1,
		Status:      models.StatusCapturing,
		ExpiresAt:   now.Add(24 * time.Hour),
		PhotoCount:  1,
	}
	var existing models.Session
	err := db.Where("session_id = ?", session.SessionID).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return &session, db.Create(&session).Error
	}
	if err != nil {
		return nil, err
	}
	return &existing, db.Model(&existing).Updates(session).Error
}

func seedPhoto(db *gorm.DB, userID uint, templateID uint, sessionID string, now time.Time) (*models.Photo, error) {
	photo := models.Photo{
		UserID:            &userID,
		TemplateID:        templateID,
		SessionID:         sessionID,
		OriginalURL:       "/uploads/photos/seed-original.jpg",
		ProcessedURL:      "/uploads/processed/seed-processed.jpg",
		ThumbnailURL:      "/uploads/thumbnails/seed-thumb.jpg",
		FileName:          "seed-processed.jpg",
		FileSize:          204800,
		MimeType:          "image/jpeg",
		Width:             1200,
		Height:            1800,
		Status:            "completed",
		ProcessingStatus:  "completed",
		ProcessedAt:       &now,
		CustomData:        `{}`,
		Title:             "Seed Photo",
		EventName:         "Seed Launch Event",
		StorageProvider:   "local",
		StoragePath:       "/uploads/processed/seed-processed.jpg",
		OriginalObjectKey: "seed-original.jpg",
	}
	var existing models.Photo
	err := db.Where("file_name = ?", photo.FileName).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return &photo, db.Create(&photo).Error
	}
	if err != nil {
		return nil, err
	}
	return &existing, db.Model(&existing).Updates(photo).Error
}

func seedOrder(db *gorm.DB, userID uint, now time.Time) (*models.Order, error) {
	order := models.Order{
		UserID:           userID,
		OrderNumber:      "SEED-ORDER-0001",
		Type:             models.OrderTypeSubscription,
		Status:           models.OrderStatusPending,
		Amount:           49000,
		Currency:         "IDR",
		Tax:              5390,
		TotalAmount:      54390,
		PaymentMethod:    "qris",
		PaymentProvider:  "gopay",
		SubscriptionPlan: "basic",
		BillingPeriod:    "monthly",
		StartDate:        &now,
		EndDate:          ptrTime(now.AddDate(0, 1, 0)),
		Metadata:         `{}`,
	}
	var existing models.Order
	err := db.Where("order_number = ?", order.OrderNumber).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return &order, db.Create(&order).Error
	}
	if err != nil {
		return nil, err
	}
	return &existing, db.Model(&existing).Updates(order).Error
}

func seedQRISPayment(db *gorm.DB, orderID uint, user *models.User, now time.Time) error {
	payment := models.QRISPayment{
		OrderID:            orderID,
		QRISString:         "00020101021226670016ID.CO.SEED.WWW01189360000000000000000215SEEDORDER00010303UMI51440014ID.CO.QRIS.WWW0215ID10230000000030303UMI520458125303360540854390.005802ID5911PHOTOBOOTH6007JAKARTA6105123456304ABCD",
		QRISImageURL:       "/uploads/qris/seed-order-0001.png",
		GoPayTransactionID: "SEED-GOPAY-0001",
		GoPayMerchantID:    "SEED-MERCHANT",
		GoPayTerminalID:    "SEED-TERMINAL",
		Amount:             54390,
		Currency:           "IDR",
		Status:             "pending",
		ExpiresAt:          now.Add(15 * time.Minute),
		CustomerName:       user.Name,
		CustomerPhone:      user.Phone,
		CustomerEmail:      user.Email,
		CallbackURL:        "/api/v1/webhooks/gopay",
		Metadata:           `{}`,
	}
	var existing models.QRISPayment
	err := db.Where("go_pay_transaction_id = ?", payment.GoPayTransactionID).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return db.Create(&payment).Error
	}
	if err != nil {
		return err
	}
	return db.Model(&existing).Updates(payment).Error
}

func seedAnalytics(db *gorm.DB, userID uint, templateID uint, photoID uint, orderID uint, now time.Time) error {
	events := []models.Analytics{
		{Date: now, UserID: &userID, EventType: "photo_created", PhotoID: &photoID, TemplateID: &templateID, Metadata: `{}`, IPAddress: "127.0.0.1"},
		{Date: now, UserID: &userID, EventType: "template_used", TemplateID: &templateID, Metadata: `{}`, IPAddress: "127.0.0.1"},
		{Date: now, UserID: &userID, EventType: "order_created", OrderID: &orderID, Metadata: `{}`, IPAddress: "127.0.0.1"},
	}
	if err := db.Where("event_type IN ?", []string{"photo_created", "template_used", "order_created"}).Delete(&models.Analytics{}).Error; err != nil {
		return err
	}
	for _, event := range events {
		if err := db.Create(&event).Error; err != nil {
			return err
		}
	}

	for i := 0; i < 14; i++ {
		date := time.Date(now.Year(), now.Month(), now.Day()-i, 0, 0, 0, 0, time.UTC)
		stats := models.DailyStats{Date: date, NewUsers: 2 + i, ActiveUsers: 10 + i, PhotosCreated: 5 + i, PhotosDownloaded: 3 + i, TemplatesUsed: 4 + i, Revenue: float64(50000 + i*10000), OrdersCount: 1 + i}
		var existing models.DailyStats
		err := db.Where("date = ?", date).First(&existing).Error
		if err == gorm.ErrRecordNotFound {
			if err := db.Create(&stats).Error; err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := db.Model(&existing).Updates(stats).Error; err != nil {
			return err
		}
	}
	return nil
}

func seedAuditLogs(db *gorm.DB, adminID uint, userID uint, now time.Time) error {
	logs := []models.AuditLog{
		{UserID: &adminID, ActorEmail: adminEmail, ActorName: "Seed Admin", ActorRole: "admin", Action: "CREATE", Resource: "template", ResourceID: "classic-white", Method: "POST", Path: "/api/v1/admin/templates", IPAddress: "127.0.0.1", OldValues: `{}`, NewValues: `{}`, Metadata: `{}`, Status: "success", CreatedAt: now.Add(-2 * time.Hour)},
		{UserID: &userID, ActorEmail: userEmail, ActorName: "Seed User", ActorRole: "user", Action: "CREATE", Resource: "session", ResourceID: "seed-session-basic", Method: "POST", Path: "/api/v1/sessions", IPAddress: "127.0.0.1", OldValues: `{}`, NewValues: `{}`, Metadata: `{}`, Status: "success", CreatedAt: now.Add(-1 * time.Hour)},
	}
	if err := db.Where("actor_email IN ?", []string{adminEmail, userEmail}).Delete(&models.AuditLog{}).Error; err != nil {
		return err
	}
	for _, entry := range logs {
		if err := db.Create(&entry).Error; err != nil {
			return err
		}
	}
	return nil
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
