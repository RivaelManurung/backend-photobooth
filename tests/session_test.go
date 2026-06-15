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

type SessionTestSuite struct {
	suite.Suite
	router      *gin.Engine
	handler     *handlers.SessionHandler
	cfg         *config.Config
	accessToken string
	userID      uint
	templateID  uint
}

func (suite *SessionTestSuite) SetupSuite() {
	// Setup test database
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	assert.NoError(suite.T(), err)

	database.DB = db
	assert.NoError(suite.T(), database.AutoMigrate())

	// Setup config
	suite.cfg = &config.Config{
		JWT: config.JWTConfig{
			Secret:            "test-secret-key-session",
			AccessExpiration:  15 * time.Minute,
			RefreshExpiration: 7 * 24 * time.Hour,
		},
	}

	// Create test user
	user := models.User{
		Name:             "Session Test User",
		Email:            "session@test.com",
		Password:         "password123",
		IsActive:         true,
		SubscriptionPlan: "premium",
	}
	database.DB.Create(&user)
	suite.userID = user.ID

	// Generate token
	token, _ := middleware.GenerateToken(&user, suite.cfg)
	suite.accessToken = token

	// Create test template
	template := models.Template{
		Name:         "Test Template",
		Slug:         "test-template",
		Category:     "classic",
		LayoutType:   "single",
		PhotoCount:   1,
		Orientation:  "portrait",
		IsActive:     true,
		IsPremium:    false,
		RequiredPlan: "free",
	}
	database.DB.Create(&template)
	suite.templateID = template.ID

	// Setup handler
	sessionService := &services.SessionService{}
	suite.handler = handlers.NewSessionHandler(sessionService)

	// Setup router
	gin.SetMode(gin.TestMode)
	suite.router = gin.New()

	v1 := suite.router.Group("/api/v1")
	v1.Use(middleware.AuthMiddleware(suite.cfg, nil))
	{
		sessions := v1.Group("/sessions")
		{
			sessions.POST("", suite.handler.CreateSession)
			sessions.GET("", suite.handler.GetUserSessions)
			sessions.GET("/:session_id", suite.handler.GetSession)
			sessions.PUT("/:session_id", suite.handler.UpdateSession)
			sessions.DELETE("/:session_id", suite.handler.DeleteSession)
			sessions.POST("/:session_id/complete", suite.handler.EndSession)
		}
	}
}

func (suite *SessionTestSuite) TearDownSuite() {
	sqlDB, _ := database.DB.DB()
	sqlDB.Close()
}

func (suite *SessionTestSuite) SetupTest() {
	// Clean sessions before each test
	database.DB.Exec("DELETE FROM sessions")
}

func (suite *SessionTestSuite) TestCreateSession() {
	payload := map[string]interface{}{
		"template_id":  suite.templateID,
		"event_name":   "Test Event",
		"layout_count": 2,
		"duration":     2,
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/sessions", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusCreated, w.Code)

	var response map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &response)

	session := response["session"].(map[string]interface{})
	assert.NotNil(suite.T(), session["id"])
	assert.Equal(suite.T(), "CAPTURING", session["status"])
}

func (suite *SessionTestSuite) TestCreateSessionInvalidTemplate() {
	payload := map[string]interface{}{
		"template_id":  999, // Non-existent template
		"event_name":   "Test Event",
		"layout_count": 2,
		"duration":     2,
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/sessions", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusNotFound, w.Code)
}

func (suite *SessionTestSuite) TestGetSessions() {
	// Create test sessions
	for i := 0; i < 3; i++ {
		session := models.Session{
			SessionID:  fmt.Sprintf("test-sess-%d-%d", time.Now().UnixNano(), i),
			Token:      fmt.Sprintf("test-token-%d-%d", time.Now().UnixNano(), i),
			UserID:     &suite.userID,
			TemplateID: suite.templateID,
			Status:     models.StatusCapturing,
			ExpiresAt:  time.Now().Add(1 * time.Hour),
		}
		database.DB.Create(&session)
	}

	req, _ := http.NewRequest("GET", "/api/v1/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	var response map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &response)

	sessions := response["sessions"].([]interface{})
	assert.GreaterOrEqual(suite.T(), len(sessions), 3)
}

func (suite *SessionTestSuite) TestGetSessionsPagination() {
	// Create multiple sessions
	for i := 0; i < 15; i++ {
		session := models.Session{
			SessionID:  fmt.Sprintf("test-sess-pag-%d-%d", time.Now().UnixNano(), i),
			Token:      fmt.Sprintf("test-token-pag-%d-%d", time.Now().UnixNano(), i),
			UserID:     &suite.userID,
			TemplateID: suite.templateID,
			Status:     models.StatusCapturing,
			ExpiresAt:  time.Now().Add(1 * time.Hour),
		}
		database.DB.Create(&session)
	}

	req, _ := http.NewRequest("GET", "/api/v1/sessions?page=1&limit=10", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	var response map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &response)

	sessions := response["sessions"].([]interface{})
	assert.Equal(suite.T(), 10, len(sessions))
	assert.Equal(suite.T(), float64(15), response["total"])
}

func (suite *SessionTestSuite) TestGetSingleSession() {
	// Create test session
	sessionID := fmt.Sprintf("test-sess-single-%d", time.Now().UnixNano())
	session := models.Session{
		SessionID:  sessionID,
		Token:      fmt.Sprintf("test-token-single-%d", time.Now().UnixNano()),
		UserID:     &suite.userID,
		TemplateID: suite.templateID,
		Status:     models.StatusCapturing,
		ExpiresAt:  time.Now().Add(1 * time.Hour),
	}
	database.DB.Create(&session)

	req, _ := http.NewRequest("GET", "/api/v1/sessions/"+session.SessionID, nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	var response map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &response)

	sessionData := response["session"].(map[string]interface{})
	assert.Equal(suite.T(), models.StatusCapturing, sessionData["status"])
}

func (suite *SessionTestSuite) TestGetSessionNotFound() {
	req, _ := http.NewRequest("GET", "/api/v1/sessions/999", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusNotFound, w.Code)
}

func (suite *SessionTestSuite) TestUpdateSession() {
	// Create test session
	session := models.Session{
		SessionID:  fmt.Sprintf("test-sess-update-%d", time.Now().UnixNano()),
		Token:      fmt.Sprintf("test-token-update-%d", time.Now().UnixNano()),
		UserID:     &suite.userID,
		TemplateID: suite.templateID,
		Status:     models.StatusCapturing,
		ExpiresAt:  time.Now().Add(1 * time.Hour),
	}
	database.DB.Create(&session)

	payload := map[string]interface{}{
		"status":     models.StatusProcessing,
		"event_name": "Updated Event",
	}

	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("PUT", "/api/v1/sessions/"+session.SessionID, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	// Verify update
	var updatedSession models.Session
	database.DB.First(&updatedSession, session.ID)
	assert.Equal(suite.T(), models.StatusProcessing, updatedSession.Status)
}

func (suite *SessionTestSuite) TestCompleteSession() {
	// Create test session
	session := models.Session{
		SessionID:  fmt.Sprintf("test-sess-complete-%d", time.Now().UnixNano()),
		Token:      fmt.Sprintf("test-token-complete-%d", time.Now().UnixNano()),
		UserID:     &suite.userID,
		TemplateID: suite.templateID,
		Status:     models.StatusPaid,
		ExpiresAt:  time.Now().Add(1 * time.Hour),
	}
	database.DB.Create(&session)

	req, _ := http.NewRequest("POST", "/api/v1/sessions/"+session.SessionID+"/complete", nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	// Verify session is completed
	var completedSession models.Session
	database.DB.First(&completedSession, session.ID)
	assert.Equal(suite.T(), models.StatusCompleted, completedSession.Status)
}

func (suite *SessionTestSuite) TestDeleteSession() {
	// Create test session
	session := models.Session{
		SessionID:  fmt.Sprintf("test-sess-delete-%d", time.Now().UnixNano()),
		Token:      fmt.Sprintf("test-token-delete-%d", time.Now().UnixNano()),
		UserID:     &suite.userID,
		TemplateID: suite.templateID,
		Status:     models.StatusCapturing,
		ExpiresAt:  time.Now().Add(1 * time.Hour),
	}
	database.DB.Create(&session)

	req, _ := http.NewRequest("DELETE", "/api/v1/sessions/"+session.SessionID, nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusOK, w.Code)

	// Verify session is soft deleted
	var deletedSession models.Session
	err := database.DB.First(&deletedSession, session.ID).Error
	assert.Error(suite.T(), err)
}

func (suite *SessionTestSuite) TestDeleteSessionUnauthorized() {
	// Create session for another user
	otherUser := models.User{
		Name:     "Other User",
		Email:    "other@session.com",
		Password: "password123",
		IsActive: true,
	}
	database.DB.Create(&otherUser)

	session := models.Session{
		SessionID:  fmt.Sprintf("test-sess-unauth-%d", time.Now().UnixNano()),
		Token:      fmt.Sprintf("test-token-unauth-%d", time.Now().UnixNano()),
		UserID:     &otherUser.ID,
		TemplateID: suite.templateID,
		Status:     models.StatusCapturing,
		ExpiresAt:  time.Now().Add(1 * time.Hour),
	}
	database.DB.Create(&session)

	req, _ := http.NewRequest("DELETE", "/api/v1/sessions/"+session.SessionID, nil)
	req.Header.Set("Authorization", "Bearer "+suite.accessToken)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusForbidden, w.Code)
}

func (suite *SessionTestSuite) TestSessionEndpointsWithoutAuth() {
	req, _ := http.NewRequest("GET", "/api/v1/sessions", nil)

	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)

	assert.Equal(suite.T(), http.StatusUnauthorized, w.Code)
}

func TestSessionTestSuite(t *testing.T) {
	suite.Run(t, new(SessionTestSuite))
}
