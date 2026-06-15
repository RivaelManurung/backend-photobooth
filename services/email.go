package services

import (
	"backendphotobooth/config"
	"backendphotobooth/models"
	"bytes"
	"fmt"
	"html/template"
	"log"
	"net/smtp"
	"strings"
	"sync"
)

type EmailService struct {
	config    *config.Config
	templates map[string]*EmailTemplate
	loadOnce  sync.Once
}

func NewEmailService(cfg *config.Config) *EmailService {
	return &EmailService{config: cfg}
}

// SendWelcomeEmail sends welcome email to new user
func (s *EmailService) SendWelcomeEmail(user *models.User) error {
	subject := "Welcome to Photo Booth!"
	body := fmt.Sprintf(`
		<h1>Welcome %s!</h1>
		<p>Thank you for registering at Photo Booth.</p>
		<p>You're currently on the <strong>%s</strong> plan.</p>
		<p>Start creating amazing photo strips now!</p>
		<br>
		<p>Best regards,<br>Photo Booth Team</p>
	`, user.Name, user.SubscriptionPlan)

	return s.sendEmail(user.Email, subject, body)
}

// SendVerificationEmail sends email verification link
func (s *EmailService) SendVerificationEmail(user *models.User, verificationURL string) error {
	subject := "Verify Your Email"
	body := fmt.Sprintf(`
		<h1>Email Verification</h1>
		<p>Hi %s,</p>
		<p>Please verify your email address by clicking the link below:</p>
		<p><a href="%s">Verify Email</a></p>
		<p>This link will expire in 24 hours.</p>
		<br>
		<p>If you didn't create this account, please ignore this email.</p>
	`, user.Name, verificationURL)

	return s.sendEmail(user.Email, subject, body)
}

// SendPasswordResetEmail sends password reset link
func (s *EmailService) SendPasswordResetEmail(user *models.User, resetURL string) error {
	subject := "Reset Your Password"
	body := fmt.Sprintf(`
		<h1>Password Reset Request</h1>
		<p>Hi %s,</p>
		<p>We received a request to reset your password. Click the link below to reset it:</p>
		<p><a href="%s">Reset Password</a></p>
		<p>This link will expire in 1 hour.</p>
		<br>
		<p>If you didn't request this, please ignore this email.</p>
	`, user.Name, resetURL)

	return s.sendEmail(user.Email, subject, body)
}

// SendOrderConfirmation sends order confirmation email
func (s *EmailService) SendOrderConfirmation(user *models.User, order *models.Order) error {
	subject := "Order Confirmation - " + order.OrderNumber
	body := fmt.Sprintf(`
		<h1>Order Confirmation</h1>
		<p>Hi %s,</p>
		<p>Thank you for your order!</p>
		<h3>Order Details:</h3>
		<ul>
			<li>Order Number: <strong>%s</strong></li>
			<li>Plan: <strong>%s</strong></li>
			<li>Amount: <strong>Rp %s</strong></li>
			<li>Status: <strong>%s</strong></li>
		</ul>
		<p>You can view your order details in your account dashboard.</p>
		<br>
		<p>Best regards,<br>Photo Booth Team</p>
	`, user.Name, order.OrderNumber, order.SubscriptionPlan,
		formatCurrency(order.TotalAmount), order.Status)

	return s.sendEmail(user.Email, subject, body)
}

// SendSubscriptionRenewalReminder sends renewal reminder
func (s *EmailService) SendSubscriptionRenewalReminder(user *models.User, daysLeft int) error {
	subject := "Subscription Renewal Reminder"
	body := fmt.Sprintf(`
		<h1>Subscription Renewal</h1>
		<p>Hi %s,</p>
		<p>Your <strong>%s</strong> subscription will expire in <strong>%d days</strong>.</p>
		<p>To continue enjoying premium features, please renew your subscription.</p>
		<p><a href="https://yourdomain.com/pricing">Renew Now</a></p>
		<br>
		<p>Best regards,<br>Photo Booth Team</p>
	`, user.Name, user.SubscriptionPlan, daysLeft)

	return s.sendEmail(user.Email, subject, body)
}

// SendPhotoReadyNotification sends notification when photo is ready
func (s *EmailService) SendPhotoReadyNotification(user *models.User, photo *models.Photo) error {
	subject := "Your Photo is Ready!"
	body := fmt.Sprintf(`
		<h1>Photo Ready!</h1>
		<p>Hi %s,</p>
		<p>Your photo has been processed and is ready to download!</p>
		<p><a href="https://yourdomain.com/photos/%d">View Photo</a></p>
		<br>
		<p>Best regards,<br>Photo Booth Team</p>
	`, user.Name, photo.ID)

	return s.sendEmail(user.Email, subject, body)
}

// sendEmail sends email using the configured driver.
func (s *EmailService) sendEmail(to, subject, body string) error {
	if s == nil || s.config == nil {
		return fmt.Errorf("email service is not initialized")
	}
	if to == "" {
		return fmt.Errorf("recipient address is required")
	}
	if subject == "" {
		return fmt.Errorf("email subject is required")
	}

	switch strings.ToLower(s.config.Email.Driver) {
	case "", "disabled":
		return nil
	case "log":
		log.Printf("[email:log] to=%s subject=%q body=%s", to, subject, body)
		return nil
	case "smtp":
		return s.sendViaSMTP(to, subject, body)
	default:
		return fmt.Errorf("unsupported email driver %q", s.config.Email.Driver)
	}
}

// sendViaSMTP delivers an email via the SMTP protocol.
func (s *EmailService) sendViaSMTP(to, subject, body string) error {
	cfg := s.config.Email
	if cfg.SMTPHost == "" {
		return fmt.Errorf("SMTP host is not configured")
	}
	if cfg.SMTPPort <= 0 || cfg.SMTPPort > 65535 {
		return fmt.Errorf("SMTP port %d is invalid", cfg.SMTPPort)
	}
	if cfg.FromEmail == "" {
		return fmt.Errorf("sender email address is not configured")
	}

	var auth smtp.Auth
	if cfg.SMTPUser != "" || cfg.SMTPPassword != "" {
		auth = smtp.PlainAuth("", cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPHost)
	}

	msg := []byte(fmt.Sprintf(
		"From: %s <%s>\r\n"+
			"To: %s\r\n"+
			"Subject: %s\r\n"+
			"MIME-Version: 1.0\r\n"+
			"Content-Type: text/html; charset=UTF-8\r\n"+
			"\r\n"+
			"%s\r\n",
		cfg.FromName,
		cfg.FromEmail,
		to,
		subject,
		body,
	))

	addr := fmt.Sprintf("%s:%d", cfg.SMTPHost, cfg.SMTPPort)
	return smtp.SendMail(addr, auth, cfg.FromEmail, []string{to}, msg)
}

// Helper function to format currency
func formatCurrency(amount float64) string {
	return fmt.Sprintf("%.0f", amount)
}

// SendBulkEmail sends email to multiple recipients
func (s *EmailService) SendBulkEmail(recipients []string, subject, body string) error {
	if len(recipients) == 0 {
		return fmt.Errorf("no recipients provided")
	}
	if subject == "" {
		return fmt.Errorf("subject is required")
	}

	var failures []string
	for _, recipient := range recipients {
		if err := s.sendEmail(recipient, subject, body); err != nil {
			log.Printf("Failed to send email to %s: %v", recipient, err)
			failures = append(failures, fmt.Sprintf("%s: %v", recipient, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("bulk email had %d failure(s): %s", len(failures), strings.Join(failures, "; "))
	}
	return nil
}

// Email templates
type EmailTemplate struct {
	Subject string
	Body    *template.Template
}

// loadTemplates parses and returns the built-in email templates.
// It is called once by LoadEmailTemplates and cached for the lifetime of the service.
func (s *EmailService) loadTemplates() map[string]*EmailTemplate {
	templates := make(map[string]*EmailTemplate)

	// Welcome email template
	welcomeTmpl, err := template.New("welcome").Parse(`
		<!DOCTYPE html>
		<html>
		<head>
			<style>
				body { font-family: Arial, sans-serif; line-height: 1.6; }
				.container { max-width: 600px; margin: 0 auto; padding: 20px; }
				.header { background: #4CAF50; color: white; padding: 20px; text-align: center; }
				.content { padding: 20px; background: #f9f9f9; }
				.button { background: #4CAF50; color: white; padding: 10px 20px; text-decoration: none; display: inline-block; margin: 10px 0; }
			</style>
		</head>
		<body>
			<div class="container">
				<div class="header">
					<h1>Welcome to Photo Booth!</h1>
				</div>
				<div class="content">
					<h2>Hi {{.Name}},</h2>
					<p>Thank you for joining Photo Booth! We're excited to have you.</p>
					<p>You're currently on the <strong>{{.Plan}}</strong> plan.</p>
					<a href="{{.DashboardURL}}" class="button">Go to Dashboard</a>
				</div>
			</div>
		</body>
		</html>
	`)
	if err != nil {
		log.Printf("failed to parse welcome email template: %v", err)
		return templates
	}

	templates["welcome"] = &EmailTemplate{
		Subject: "Welcome to Photo Booth!",
		Body:    welcomeTmpl,
	}

	return templates
}

// LoadEmailTemplates loads email templates from files
func (s *EmailService) LoadEmailTemplates() map[string]*EmailTemplate {
	if s == nil {
		return nil
	}
	s.loadOnce.Do(func() {
		loaded := s.loadTemplates()
		if loaded == nil {
			loaded = make(map[string]*EmailTemplate)
		}
		s.templates = loaded
	})
	if s.templates == nil {
		return nil
	}
	// Return a shallow copy to prevent callers from mutating the internal cache.
	cpy := make(map[string]*EmailTemplate, len(s.templates))
	for k, v := range s.templates {
		cpy[k] = v
	}
	return cpy
}

// SendTemplatedEmail sends email using template
func (s *EmailService) SendTemplatedEmail(to, templateName string, data interface{}) error {
	if s == nil || s.config == nil {
		return fmt.Errorf("email service is not initialized")
	}
	if to == "" {
		return fmt.Errorf("recipient address is required")
	}
	if templateName == "" {
		return fmt.Errorf("template name is required")
	}

	templates := s.LoadEmailTemplates()
	if templates == nil {
		return fmt.Errorf("email templates are not available")
	}
	tmpl, exists := templates[templateName]
	if !exists {
		return fmt.Errorf("template %s not found", templateName)
	}
	if tmpl == nil || tmpl.Body == nil {
		return fmt.Errorf("template %s is not initialized", templateName)
	}

	var body bytes.Buffer
	if err := tmpl.Body.Execute(&body, data); err != nil {
		return fmt.Errorf("failed to execute template %s: %w", templateName, err)
	}

	return s.sendEmail(to, tmpl.Subject, body.String())
}
