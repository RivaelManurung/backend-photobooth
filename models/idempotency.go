package models

import (
	"time"

	"gorm.io/gorm"
)

type IdempotencyKey struct {
	ID        uint           `gorm:"primarykey" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`

	UserID         uint   `gorm:"not null;index:idx_idempotency_user_action_key,unique" json:"user_id"`
	Action         string `gorm:"not null;index:idx_idempotency_user_action_key,unique" json:"action"`
	IdempotencyKey string `gorm:"not null;index:idx_idempotency_user_action_key,unique" json:"idempotency_key"`

	RequestHash  string    `gorm:"not null" json:"request_hash"`
	ResponseBody string    `gorm:"type:text" json:"response_body"`
	StatusCode   int       `json:"status_code"`
	ExpiresAt    time.Time `gorm:"index" json:"expires_at"`
}
