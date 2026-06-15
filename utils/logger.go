package utils

import (
	"log"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var Logger *zap.Logger

// InitLogger initializes a zap logger
func InitLogger(env string) {
	var config zap.Config

	if env == "release" {
		config = zap.NewProductionConfig()
	} else {
		config = zap.NewDevelopmentConfig()
		config.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}

	var err error
	Logger, err = config.Build()
	if err != nil {
		log.Fatalf("can't initialize zap logger: %v", err)
	}
}

// GetRequestLogger returns a logger with request_id field
func GetRequestLogger(c interface{}) *zap.Logger {
	if Logger == nil {
		return zap.NewNop()
	}

	if c == nil {
		return Logger
	}

	// Try to extract request_id from gin.Context or compatible interface
	if ctx, ok := c.(interface {
		Get(string) (interface{}, bool)
	}); ok {
		if rid, exists := ctx.Get("request_id"); exists {
			if ridStr, ok := rid.(string); ok {
				return Logger.With(zap.String("request_id", ridStr))
			}
		}
	}

	return Logger
}
