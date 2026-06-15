package models

import "time"

// DailyAnalyticsStat stores pre-aggregated analytics metrics for a single
// calendar day. It is populated by AnalyticsService.AggregateDailyStats and
// allows dashboards to query fast, compact summaries instead of scanning the
// potentially large analytics_events table.
type DailyAnalyticsStat struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Date         time.Time `gorm:"index;uniqueIndex:idx_daily_stats_date_event" json:"date"`
	EventName    string    `gorm:"uniqueIndex:idx_daily_stats_date_event" json:"event_name"`
	Count        int64     `json:"count"`
	UniqueActors int64     `json:"unique_actors"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}
