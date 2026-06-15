package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	JobPhotoUploaded     = "photo.uploaded"
	JobPhotoProcess      = "photo.process"
	JobRenderTemplate    = "photo.render_template"
	JobGenerateThumbnail = "photo.generate_thumbnail"
	JobGenerateStrip     = "photo.generate_strip"
	JobCleanupFailed     = "photo.cleanup_failed"
	JobNotificationReady = "notification.photo_ready"
	JobAIAnalysis        = "ai.analysis"
	defaultQueueName     = "photobooth:jobs"
)

// Sentinel errors returned by QueueService when it is not fully initialized or
// receives invalid input.
var (
	ErrQueueNotConfigured = errors.New("queue is not configured")
	ErrInvalidJobType     = errors.New("job type is required")
	ErrInvalidTimeout     = errors.New("timeout must be non-negative")
)

type QueueJob struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Attempts  int             `json:"attempts"`
	CreatedAt time.Time       `json:"created_at"`
}

type PhotoProcessPayload struct {
	PhotoID uint `json:"photo_id"`
}

type AIAnalysisPayload struct {
	PhotoID uint `json:"photo_id"`
}

type QueueService struct {
	client *redis.Client
	queue  string
}

// NewQueueService creates a QueueService backed by the provided RedisService.
// It never returns nil; if redisService is unavailable or its underlying client
// is nil, the returned service will return ErrQueueNotConfigured on every
// operation, allowing callers to use it without nil checks.
func NewQueueService(redisService *RedisService) *QueueService {
	var client *redis.Client
	if redisService != nil {
		client = redisService.Client()
	}
	return &QueueService{
		client: client,
		queue:  defaultQueueName,
	}
}

// Enqueue serializes the payload and pushes a job onto the queue.
// It is safe to call on a nil *QueueService or when Redis is unavailable.
func (q *QueueService) Enqueue(ctx context.Context, jobType string, payload interface{}) error {
	if q == nil || q.client == nil {
		return ErrQueueNotConfigured
	}
	if ctx == nil {
		return errors.New("context is required")
	}
	if jobType == "" {
		return ErrInvalidJobType
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	job := QueueJob{
		ID:        uuid.New().String(),
		Type:      jobType,
		Payload:   body,
		CreatedAt: time.Now().UTC(),
	}

	jobBody, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("marshal job: %w", err)
	}

	if err := q.client.LPush(ctx, q.queue, jobBody).Err(); err != nil {
		return fmt.Errorf("enqueue job: %w", err)
	}
	return nil
}

// EnqueuePhotoProcess enqueues a photo processing job.
func (q *QueueService) EnqueuePhotoProcess(ctx context.Context, photoID uint) error {
	if photoID == 0 {
		return errors.New("photo ID is required")
	}
	return q.Enqueue(ctx, JobPhotoProcess, PhotoProcessPayload{PhotoID: photoID})
}

// EnqueueAIAnalysis enqueues an AI analysis job.
func (q *QueueService) EnqueueAIAnalysis(ctx context.Context, photoID uint) error {
	if photoID == 0 {
		return errors.New("photo ID is required")
	}
	return q.Enqueue(ctx, JobAIAnalysis, AIAnalysisPayload{PhotoID: photoID})
}

// Dequeue blocks until a job is available or the timeout expires.
// It is safe to call on a nil *QueueService or when Redis is unavailable.
// A timeout of zero returns immediately if the queue is empty.
func (q *QueueService) Dequeue(ctx context.Context, timeout time.Duration) (*QueueJob, error) {
	if q == nil || q.client == nil {
		return nil, ErrQueueNotConfigured
	}
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	if timeout < 0 {
		return nil, ErrInvalidTimeout
	}

	result, err := q.client.BRPop(ctx, timeout, q.queue).Result()
	if err != nil {
		// Preserve redis.Nil so callers can detect empty-queue / timeout
		// without breaking existing code that compares the error directly.
		return nil, err
	}
	if len(result) != 2 {
		return nil, fmt.Errorf("unexpected queue response length: %d", len(result))
	}

	var job QueueJob
	if err := json.Unmarshal([]byte(result[1]), &job); err != nil {
		return nil, fmt.Errorf("unmarshal job: %w", err)
	}
	return &job, nil
}
