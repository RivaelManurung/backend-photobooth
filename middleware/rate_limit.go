package middleware

import (
	"backendphotobooth/services"
	"backendphotobooth/utils"
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// RedisRateLimitMiddleware limits requests per IP using Redis
func RedisRateLimitMiddleware(redis *services.RedisService, limit int, window time.Duration, keyPrefix string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if redis == nil {
			c.Next()
			return
		}

		ip := c.ClientIP()
		key := fmt.Sprintf("ratelimit:%s:%s", keyPrefix, ip)
		ctx := context.Background()

		count, err := redis.Client().Incr(ctx, key).Result()
		if err != nil {
			utils.Logger.Error("Rate limit Redis error", zap.Error(err))
			c.Next()
			return
		}

		if count == 1 {
			redis.Client().Expire(ctx, key, window)
		}

		if count > int64(limit) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"error": gin.H{
					"code":    "RATE_LIMIT_EXCEEDED",
					"message": "Too many requests. Please try again later.",
				},
			})
			return
		}

		c.Next()
	}
}
