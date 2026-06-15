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
	errInvalidDateRange        = errors.New("start date must be before or equal to end date")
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

// AggregateDailyStats computes per-event counts and unique-actor counts for
// the supplied calendar day and persists them into DailyAnalyticsStat.
//
// The operation is idempotent: existing stats for the day are replaced so
// that re-aggregation never duplicates data. It runs inside a database
// transaction and normalizes the input date to UTC midnight.
func (s *AnalyticsService) AggregateDailyStats(ctx context.Context, date time.Time) error {
	if s == nil || s.db == nil {
		return errAnalyticsNotInitialized
	}
	if ctx == nil {
		return errContextRequired
	}
	if date.IsZero() {
		return errors.New("date is required")
	}

	// Normalize to UTC midnight for deterministic boundaries.
	startOfDay := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	endOfDay := startOfDay.Add(24 * time.Hour)

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Remove any previously aggregated rows for this day so the operation
		// is safely repeatable.
		if err := tx.Where("date = ?", startOfDay).Delete(&models.DailyAnalyticsStat{}).Error; err != nil {
			return fmt.Errorf("clear existing daily stats: %w", err)
		}

		// Aggregate raw events for the day.
		type aggregationRow struct {
			EventName    string
			Count        int64
			UniqueActors int64
		}

		var rows []aggregationRow
		if err := tx.Model(&models.AnalyticsEvent{}).
			Select("event_name, COUNT(*) as count, COUNT(DISTINCT actor_user_id) as unique_actors").
			Where("created_at >= ? AND created_at < ?", startOfDay, endOfDay).
			Group("event_name").
			Scan(&rows).Error; err != nil {
			return fmt.Errorf("aggregate daily events: %w", err)
		}

		// Insert the aggregated rows.
		for _, r := range rows {
			stat := models.DailyAnalyticsStat{
				Date:         startOfDay,
				EventName:    r.EventName,
				Count:        r.Count,
				UniqueActors: r.UniqueActors,
			}
			if err := tx.Create(&stat).Error; err != nil {
				return fmt.Errorf("insert daily stat for %s: %w", r.EventName, err)
			}
		}

		return nil
	})
}

// GetDailyStats returns per-event aggregated counts for the inclusive date
// range [start, end] using the pre-computed DailyAnalyticsStat table.
// If no aggregated data exists the map will be empty.
func (s *AnalyticsService) GetDailyStats(ctx context.Context, start, end time.Time) (map[string]int64, error) {
	if s == nil || s.db == nil {
		return nil, errAnalyticsNotInitialized
	}
	if ctx == nil {
		return nil, errContextRequired
	}

	// Normalize to midnight so that we match the aggregated rows.
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)

	if start.After(end) {
		return nil, errInvalidDateRange
	}

	type resultRow struct {
		EventName string
		Count     int64
	}

	var rows []resultRow
	err := s.db.WithContext(ctx).
		Model(&models.DailyAnalyticsStat{}).
		Select("event_name, SUM(count) as count").
		Where("date BETWEEN ? AND ?", start, end).
		Group("event_name").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("query daily stats: %w", err)
	}

	stats := make(map[string]int64, len(rows))
	for _, r := range rows {
		stats[r.EventName] = r.Count
	}
	return stats, nil
}

func (s *AnalyticsService) GetDashboardStats(ctx context.Context, start, end time.Time) (map[string]int64, error) {
	if s == nil || s.db == nil {
		return nil, errAnalyticsNotInitialized
	}
	if ctx == nil {
		return nil, errContextRequired
	}
	if start.After(end) {
		return nil, errInvalidDateRange
	}

	var count int64
	err := s.db.WithContext(ctx).
		Model(&models.AnalyticsEvent{}).
		Where("created_at BETWEEN ? AND ?", start, end).
		Count(&count).Error
	return map[string]int64{"events": count}, err
}
