package middleware

import (
	"backendphotobooth/database"
	"backendphotobooth/models"
	"backendphotobooth/utils"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"time"

	"github.com/gin-gonic/gin"
)

type responseBodyWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

func (r responseBodyWriter) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func IdempotencyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader("Idempotency-Key")
		if key == "" {
			c.Next()
			return
		}

		// Validate key length and charset
		if len(key) > 128 {
			utils.BadRequest(c, "Idempotency-Key too long")
			return
		}

		user, err := GetCurrentUser(c)
		if err != nil {
			c.Next()
			return
		}

		action := c.Request.Method + ":" + c.Request.URL.Path

		// Calculate request hash
		var bodyBytes []byte
		if c.Request.Body != nil {
			bodyBytes, _ = io.ReadAll(c.Request.Body)
			c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
		}
		hash := sha256.Sum256(bodyBytes)
		requestHash := hex.EncodeToString(hash[:])

		// Check for existing record
		var record models.IdempotencyKey
		err = database.DB.Where("user_id = ? AND action = ? AND idempotency_key = ?", user.ID, action, key).First(&record).Error
		if err == nil {
			// Found record
			if record.RequestHash != requestHash {
				utils.Conflict(c, "Idempotency-Key already used with different payload")
				return
			}

			// Return stored response
			c.Data(record.StatusCode, "application/json", []byte(record.ResponseBody))
			c.Abort()
			return
		}

		// Not found, process request and capture response
		w := &responseBodyWriter{body: &bytes.Buffer{}, ResponseWriter: c.Writer}
		c.Writer = w

		c.Next()

		// Only store successful or certain responses
		if c.Writer.Status() < 500 {
			expiresAt := time.Now().Add(24 * time.Hour)
			newRecord := models.IdempotencyKey{
				UserID:         user.ID,
				Action:         action,
				IdempotencyKey: key,
				RequestHash:    requestHash,
				ResponseBody:   w.body.String(),
				StatusCode:     c.Writer.Status(),
				ExpiresAt:      expiresAt,
			}
			database.DB.Create(&newRecord)
		}
	}
}
