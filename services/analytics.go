package services

import (
	"backendphotobooth/models"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

type AnalyticsSink interface {
	Track(ctx context.Context, event models.AnalyticsEvent) error
}

type AnalyticsService struct {
	db *gorm.DB
}

func NewAnalyticsService(db *gorm.DB) *AnalyticsService {
	return &AnalyticsService{db: db}
}

// Sentinel errors for AnalyticsService initialization and input validation.
var (
	errAnalyticsNotInitialized = errors.New("analytics service is not initialized")
	errContextRequired         = errors.New("context is required")
)

func (s *AnalyticsService) Track(ctx context.Context, event models.AnalyticsEvent) error {
	if s == nil || s.db == nil {
		return errAnalyticsNotInitialized
	}
	if ctx == nil {
		return errContextRequired
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	return s.db.WithContext(ctx).Create(&event).Error
}

func (s *AnalyticsService) TrackWithMetadata(ctx context.Context, eventName string, actorUserID *uint, metadata map[string]interface{}) error {
	if s == nil || s.db == nil {
		return errAnalyticsNotInitialized
	}
	if ctx == nil {
		return errContextRequired
	}
	if eventName == "" {
		return errors.New("event name is required")
	}

	encoded, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("marshal analytics metadata: %w", err)
	}

	return s.Track(ctx, models.AnalyticsEvent{
		EventName:   eventName,
		ActorUserID: actorUserID,
		Metadata:    string(encoded),
	})
}

func (s *AnalyticsService) AggregateDailyStats(ctx context.Context, date time.Time) error {
	if s == nil || s.db == nil {
		return errAnalyticsNotInitialized
	}
	if ctx == nil {
		return errContextRequired
	}
	// Raw events are stored first. Aggregation is intentionally conservative and
	// can be expanded without changing event ingestion.
	return nil
}

func (s *AnalyticsService) GetDashboardStats(ctx context.Context, start, end time.Time) (map[string]int64, error) {
	if s == nil || s.db == nil {
		return nil, errAnalyticsNotInitialized
	}
	if ctx == nil {
		return nil, errContextRequired
	}

	var count int64
	err := s.db.WithContext(ctx).
		Model(&models.AnalyticsEvent{}).
		Where("created_at BETWEEN ? AND ?", start, end).
		Count(&count).Error
	return map[string]int64{"events": count}, err
}
