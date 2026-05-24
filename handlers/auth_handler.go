package handlers

import (
	"backendphotobooth/config"
	"backendphotobooth/database"
	"backendphotobooth/middleware"
	"backendphotobooth/models"
	"backendphotobooth/services"
	"backendphotobooth/utils"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type AuthHandler struct {
	config *config.Config
	redis  *services.RedisService
}

func NewAuthHandler(cfg *config.Config, redis *services.RedisService) *AuthHandler {
	return &AuthHandler{
		config: cfg,
		redis:  redis,
	}
}

type RegisterRequest struct {
	Name     string `json:"name" binding:"required,max=255"`
	Email    string `json:"email" binding:"required,email,max=255"`
	Password string `json:"password" binding:"required,min=8,max=128"`
	Phone    string `json:"phone" binding:"max=32"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email,max=255"`
	Password string `json:"password" binding:"required,min=8,max=128"`
}

type LoginResponse struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token"`
	User         *models.User `json:"user"`
}

// Register handles user registration
func (h *AuthHandler) Register(c *gin.Context) {
	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Check if user already exists
	var existingUser models.User
	if err := database.DB.Where("email = ?", req.Email).First(&existingUser).Error; err == nil {
		utils.Conflict(c, "Email already registered")
		return
	}

	// Create user
	user := models.User{
		Name:              req.Name,
		Email:             req.Email,
		Phone:             req.Phone,
		Role:              "user",
		IsActive:          true,
		SubscriptionPlan:  "free",
		VerificationToken: uuid.New().String(),
	}

	if err := user.HashPassword(req.Password); err != nil {
		utils.InternalError(c, "Failed to hash password", err)
		return
	}

	if err := database.DB.Create(&user).Error; err != nil {
		utils.InternalError(c, "Failed to create user", err)
		return
	}

	// Generate tokens
	accessToken, err := middleware.GenerateToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate token", err)
		return
	}

	refreshToken, err := middleware.GenerateRefreshToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate refresh token", err)
		return
	}

	// TODO: Send verification email

	c.JSON(http.StatusCreated, LoginResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		User:         &user,
	})
}

// Login handles user login
func (h *AuthHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Find user
	var user models.User
	if err := database.DB.Where("email = ?", req.Email).First(&user).Error; err != nil {
		utils.Unauthorized(c, "Invalid credentials")
		return
	}

	// Check password
	if !user.CheckPassword(req.Password) {
		utils.Unauthorized(c, "Invalid credentials")
		return
	}

	// Check if user is active
	if !user.IsActive {
		utils.Forbidden(c, "Account is deactivated")
		return
	}

	// Update last login
	now := time.Now()
	user.LastLoginAt = &now
	database.DB.Save(&user)

	// Generate tokens
	accessToken, err := middleware.GenerateToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate token", err)
		return
	}

	refreshToken, err := middleware.GenerateRefreshToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate refresh token", err)
		return
	}

	c.JSON(http.StatusOK, LoginResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		User:         &user,
	})
}

// GetProfile returns current user profile
func (h *AuthHandler) GetProfile(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user})
}

// UpdateProfile updates user profile
func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	var req struct {
		Name   string `json:"name" binding:"max=255"`
		Phone  string `json:"phone" binding:"max=32"`
		Avatar string `json:"avatar"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Update fields
	if req.Name != "" {
		user.Name = req.Name
	}
	if req.Phone != "" {
		user.Phone = req.Phone
	}
	if req.Avatar != "" {
		user.Avatar = req.Avatar
	}

	if err := database.DB.Save(user).Error; err != nil {
		utils.InternalError(c, "Failed to update profile", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user})
}

// ChangePassword changes user password
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password" binding:"required,min=8,max=128"`
		NewPassword     string `json:"new_password" binding:"required,min=8,max=128"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Verify current password
	if !user.CheckPassword(req.CurrentPassword) {
		utils.Unauthorized(c, "Current password is incorrect")
		return
	}

	// Hash new password
	if err := user.HashPassword(req.NewPassword); err != nil {
		utils.InternalError(c, "Failed to hash password", err)
		return
	}

	if err := database.DB.Save(user).Error; err != nil {
		utils.InternalError(c, "Failed to update password", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Password updated successfully"})
}

// RefreshToken issues new tokens
func (h *AuthHandler) RefreshToken(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 1. Blacklist check (Rotation protection)
	if h.redis != nil {
		isBlacklisted, _ := h.redis.Client().Exists(c, "blacklist:"+req.RefreshToken).Result()
		if isBlacklisted > 0 {
			// REUSE DETECTED: A refresh token was used twice.
			// In a real app, you would invalidate all sessions for this user.
			utils.Unauthorized(c, "Token reuse detected. Please login again.")
			return
		}
	}

	// 2. Parse and validate refresh token
	token, err := jwt.ParseWithClaims(req.RefreshToken, &middleware.Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(h.config.JWT.Secret), nil
	})

	if err != nil || !token.Valid {
		utils.Unauthorized(c, "Invalid refresh token")
		return
	}

	claims, ok := token.Claims.(*middleware.Claims)
	if !ok {
		utils.Unauthorized(c, "Invalid token claims")
		return
	}

	// 3. Get user
	var user models.User
	if err := database.DB.First(&user, claims.UserID).Error; err != nil {
		utils.Unauthorized(c, "User not found")
		return
	}

	// 4. Blacklist the OLD refresh token (Rotation)
	if h.redis != nil {
		h.redis.Client().Set(c, "blacklist:"+req.RefreshToken, "1", h.config.JWT.RefreshExpiration)
	}

	// 5. Generate NEW tokens
	accessToken, err := middleware.GenerateToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate access token", err)
		return
	}

	newRefreshToken, err := middleware.GenerateRefreshToken(&user, h.config)
	if err != nil {
		utils.InternalError(c, "Failed to generate refresh token", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  accessToken,
		"refresh_token": newRefreshToken,
	})
}

// Logout handles user logout
func (h *AuthHandler) Logout(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	if authHeader != "" {
		parts := strings.Split(authHeader, " ")
		if len(parts) == 2 && parts[0] == "Bearer" {
			tokenString := parts[1]
			// Blacklist token in Redis for its remaining TTL (default 24h for safety)
			if h.redis != nil {
				h.redis.Client().Set(c, "blacklist:"+tokenString, "1", 24*time.Hour)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Logged out successfully",
	})
}
