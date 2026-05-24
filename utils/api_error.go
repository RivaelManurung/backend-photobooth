package utils

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// APIError represents the standard error response format
type APIError struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

// ErrorResponse represents the full error response body
type ErrorResponse struct {
	Success bool     `json:"success"`
	Error   APIError `json:"error"`
}

// respondWithError sends a standard error response and logs internal errors
func respondWithError(c *gin.Context, status int, code, message string, details interface{}, internalErr error) {
	if internalErr != nil {
		GetRequestLogger(c).Error("Internal error",
			zap.Error(internalErr),
			zap.String("code", code),
			zap.String("path", c.Request.URL.Path),
		)
	}

	c.AbortWithStatusJSON(status, ErrorResponse{
		Success: false,
		Error: APIError{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

// BadRequest sends a 400 Bad Request error
func BadRequest(c *gin.Context, message string) {
	respondWithError(c, http.StatusBadRequest, "BAD_REQUEST", message, nil, nil)
}

// ValidationError sends a 400 Validation Error
func ValidationError(c *gin.Context, message string, details interface{}) {
	respondWithError(c, http.StatusBadRequest, "VALIDATION_ERROR", message, details, nil)
}

// Unauthorized sends a 401 Unauthorized error
func Unauthorized(c *gin.Context, message string) {
	respondWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", message, nil, nil)
}

// Forbidden sends a 403 Forbidden error
func Forbidden(c *gin.Context, message string) {
	respondWithError(c, http.StatusForbidden, "FORBIDDEN", message, nil, nil)
}

// NotFound sends a 404 Not Found error
func NotFound(c *gin.Context, message string) {
	respondWithError(c, http.StatusNotFound, "NOT_FOUND", message, nil, nil)
}

// Conflict sends a 409 Conflict error
func Conflict(c *gin.Context, message string) {
	respondWithError(c, http.StatusConflict, "CONFLICT", message, nil, nil)
}

// InternalError sends a 500 Internal Server Error without leaking internal details
func InternalError(c *gin.Context, message string, err error) {
	respondWithError(c, http.StatusInternalServerError, "INTERNAL_ERROR", message, nil, err)
}

// SuccessResponse sends a standard success response
func SuccessResponse(c *gin.Context, status int, data interface{}) {
	if data == nil {
		c.JSON(status, gin.H{"success": true})
		return
	}
	// For backward compatibility, if data is already a gin.H, we might just want to merge or wrap it.
	// But it's safer to just return it directly if we want to preserve API contracts.
	// For now, we will assume handlers returning data as gin.H or struct.
	c.JSON(status, data)
}
