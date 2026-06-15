package handlers

import (
	"backendphotobooth/database"
	"backendphotobooth/middleware"
	"backendphotobooth/models"
	"backendphotobooth/services"
	"backendphotobooth/utils"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type SessionHandler struct {
	sessionService *services.SessionService
}

func NewSessionHandler(sessionService *services.SessionService) *SessionHandler {
	return &SessionHandler{sessionService: sessionService}
}

// CreateSession creates a new photo booth session
func (h *SessionHandler) CreateSession(c *gin.Context) {
	user, _ := middleware.GetCurrentUser(c)

	var req struct {
		EventName   string `json:"event_name" binding:"required,min=1,max=255"`
		EventType   string `json:"event_type"`
		Location    string `json:"location"`
		TemplateID  uint   `json:"template_id" binding:"required"`
		LayoutCount int    `json:"layout_count" binding:"required,min=1,max=12"`
		Duration    int    `json:"duration" binding:"required,min=1,max=168"` // Duration in hours
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Validate template
	var template models.Template
	if err := database.DB.First(&template, req.TemplateID).Error; err != nil {
		utils.NotFound(c, "Template not found")
		return
	}

	// Set default duration if not provided
	if req.Duration == 0 {
		req.Duration = 1 // 1 hour default
	}

	// Create session with random token
	token, _ := utils.GenerateRandomToken(32)
	session := models.Session{
		SessionID:   uuid.New().String(),
		Token:       token,
		EventName:   req.EventName,
		EventType:   req.EventType,
		Location:    req.Location,
		TemplateID:  req.TemplateID,
		LayoutCount: req.LayoutCount,
		Status:      models.StatusDraft,
		ExpiresAt:   time.Now().Add(time.Hour * time.Duration(req.Duration)),
	}

	if user != nil {
		session.UserID = &user.ID
	}

	if err := database.DB.Create(&session).Error; err != nil {
		utils.InternalError(c, "Failed to create session", err)
		return
	}

	// Transition to CAPTURING immediately if ready
	session.Status = models.StatusCapturing
	database.DB.Save(&session)

	// Load template
	database.DB.Preload("Template").First(&session, session.ID)

	c.JSON(http.StatusCreated, gin.H{
		"session": session,
		"message": "Session created successfully",
	})
}

// GetSession returns session details
func (h *SessionHandler) GetSession(c *gin.Context) {
	sessionID := c.Param("session_id")
	token := c.Query("token")

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).
		Preload("Template").
		Preload("Photos").
		First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	// Enforce Ownership/Token
	user, _ := middleware.GetCurrentUser(c)
	if session.UserID != nil {
		if user == nil || *session.UserID != user.ID {
			utils.Forbidden(c, "Access denied")
			return
		}
	} else if session.Token != token {
		utils.Unauthorized(c, "Invalid session token")
		return
	}

	// Check if expired
	if session.IsExpired() {
		if session.Status != models.StatusExpired {
			session.Status = models.StatusExpired
			database.DB.Save(&session)
		}
		c.AbortWithStatusJSON(http.StatusGone, gin.H{
			"success": false,
			"error": gin.H{
				"code":    "SESSION_EXPIRED",
				"message": "This session has expired",
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"session": session})
}

// GetUserSessions returns all sessions for authenticated user
func (h *SessionHandler) GetUserSessions(c *gin.Context) {
	user, err := middleware.GetCurrentUser(c)
	if err != nil {
		utils.Unauthorized(c, "Unauthorized")
		return
	}

	var sessions []models.Session
	query := database.DB.Where("user_id = ?", user.ID).Preload("Template")

	// Pagination
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	offset := (page - 1) * limit

	var total int64
	query.Model(&models.Session{}).Count(&total)

	if err := query.Order("created_at DESC").Limit(limit).Offset(offset).Find(&sessions).Error; err != nil {
		utils.InternalError(c, "Failed to fetch sessions", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"sessions": sessions,
		"total":    total,
		"page":     page,
		"limit":    limit,
	})
}

// UpdateSession updates session details
func (h *SessionHandler) UpdateSession(c *gin.Context) {
	sessionID := c.Param("session_id")

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	// Ownership check
	user, _ := middleware.GetCurrentUser(c)
	if session.UserID != nil && (user == nil || *session.UserID != user.ID) {
		utils.Forbidden(c, "Access denied")
		return
	}

	var req struct {
		EventName string `json:"event_name" binding:"required,min=1,max=255"`
		Location  string `json:"location"`
		Status    string `json:"status"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Handle State Transition
	if req.Status != "" && req.Status != session.Status {
		if !h.sessionService.CanTransition(session.Status, req.Status) {
			utils.BadRequest(c, fmt.Sprintf("invalid status transition from %s to %s", session.Status, req.Status))
			return
		}
		session.Status = req.Status
	}

	// Update other fields
	if req.EventName != "" {
		session.EventName = req.EventName
	}
	if req.Location != "" {
		session.Location = req.Location
	}

	database.DB.Save(&session)

	c.JSON(http.StatusOK, gin.H{
		"session": session,
		"message": "Session updated successfully",
	})
}

// EndSession ends an active session
func (h *SessionHandler) EndSession(c *gin.Context) {
	sessionID := c.Param("session_id")

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	if !h.sessionService.CanTransition(session.Status, models.StatusCompleted) {
		utils.BadRequest(c, "cannot complete session from current state")
		return
	}

	session.Status = models.StatusCompleted
	database.DB.Save(&session)

	c.JSON(http.StatusOK, gin.H{
		"session": session,
		"message": "Session ended successfully",
	})
}

// GetSessionPhotos returns all photos in a session
func (h *SessionHandler) GetSessionPhotos(c *gin.Context) {
	sessionID := c.Param("session_id")
	token := c.Query("token")

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	// Token/Owner validation
	user, _ := middleware.GetCurrentUser(c)
	if session.UserID != nil {
		if user == nil || *session.UserID != user.ID {
			utils.Forbidden(c, "Access denied")
			return
		}
	} else if session.Token != token {
		utils.Unauthorized(c, "Invalid token")
		return
	}

	var photos []models.Photo
	if err := database.DB.Where("session_id = ?", sessionID).
		Preload("Template").
		Order("created_at DESC").
		Find(&photos).Error; err != nil {
		utils.InternalError(c, "Failed to fetch photos", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"photos": photos,
		"total":  len(photos),
	})
}

// ExtendSession extends session expiration time
func (h *SessionHandler) ExtendSession(c *gin.Context) {
	sessionID := c.Param("session_id")

	var req struct {
		Hours int `json:"hours" binding:"required,min=1,max=168"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	// Extend expiration
	session.ExpiresAt = session.ExpiresAt.Add(time.Hour * time.Duration(req.Hours))
	if session.Status == models.StatusExpired {
		session.Status = models.StatusCapturing
	}

	database.DB.Save(&session)

	c.JSON(http.StatusOK, gin.H{
		"session": session,
		"message": "Session extended successfully",
	})
}

// DeleteSession deletes a session
func (h *SessionHandler) DeleteSession(c *gin.Context) {
	sessionID := c.Param("session_id")

	var session models.Session
	if err := database.DB.Where("session_id = ?", sessionID).First(&session).Error; err != nil {
		utils.NotFound(c, "Session not found")
		return
	}

	// Check ownership
	user, _ := middleware.GetCurrentUser(c)
	if session.UserID != nil && (user == nil || *session.UserID != user.ID) {
		utils.Forbidden(c, "Access denied")
		return
	}

	database.DB.Delete(&session)

	c.JSON(http.StatusOK, gin.H{"message": "Session deleted successfully"})
}
