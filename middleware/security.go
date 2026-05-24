package middleware

import (
	"github.com/gin-gonic/gin"
)

// SecurityMiddleware adds standard security headers to all responses
func SecurityMiddleware(env string) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Prevent page from being displayed in frames (Clickjacking protection)
		c.Header("X-Frame-Options", "DENY")

		// Prevent the browser from interpreting files as something else than declared
		c.Header("X-Content-Type-Options", "nosniff")

		// Enable XSS filtering in browsers
		c.Header("X-XSS-Protection", "1; mode=block")

		// Force HTTPS (HSTS) - only in production
		if env == "release" {
			c.Header("Strict-Transport-Security", "max-age=63072000; includeSubDomains; preload")
		}

		// Content Security Policy - strict default-src 'self'
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; font-src 'self' data:; frame-ancestors 'none'; object-src 'none';")

		c.Next()
	}
}
