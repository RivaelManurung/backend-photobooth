package services

import (
	"backendphotobooth/config"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisService struct {
	client *redis.Client
}

func NewRedisService(cfg *config.Config) (*RedisService, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is required")
	}

	addr := cfg.Redis.Addr
	if addr == "" {
		addr = fmt.Sprintf("%s:%s", cfg.Redis.Host, cfg.Redis.Port)
	}
	if addr == "" || addr == ":" {
		return nil, fmt.Errorf("redis address is not configured")
	}

	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("redis connection failed: %w", err)
	}

	fmt.Println("✅ Redis connected successfully")

	return &RedisService{
		client: client,
	}, nil
}

// Client exposes the underlying Redis client for infrastructure services such as queues.
func (r *RedisService) Client() *redis.Client {
	if r == nil {
		return nil
	}
	return r.client
}

func (r *RedisService) Ping(ctx context.Context) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	return r.client.Ping(ctx).Err()
}

// Set stores a value with expiration
func (r *RedisService) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	jsonValue, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return r.client.Set(ctx, key, jsonValue, expiration).Err()
}

// Get retrieves a value
func (r *RedisService) Get(ctx context.Context, key string, dest interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	val, err := r.client.Get(ctx, key).Result()
	if err != nil {
		return err
	}

	return json.Unmarshal([]byte(val), dest)
}

// Delete removes a key
func (r *RedisService) Delete(ctx context.Context, key string) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	return r.client.Del(ctx, key).Err()
}

// Exists checks if key exists
func (r *RedisService) Exists(ctx context.Context, key string) bool {
	if r == nil || r.client == nil {
		return false
	}
	result, err := r.client.Exists(ctx, key).Result()
	return err == nil && result > 0
}

// Increment increments a counter
func (r *RedisService) Increment(ctx context.Context, key string) (int64, error) {
	if r == nil || r.client == nil {
		return 0, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return 0, fmt.Errorf("key is required")
	}
	return r.client.Incr(ctx, key).Result()
}

// IncrementWithExpire atomically increments a counter and ensures an expiration is set.
// It uses PTTL to detect keys that lack a TTL (e.g. because an earlier EXPIRE failed)
// and sets one regardless of the current counter value, preventing permanent keys.
func (r *RedisService) IncrementWithExpire(ctx context.Context, key string, expiration time.Duration) (int64, error) {
	if r == nil || r.client == nil {
		return 0, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return 0, fmt.Errorf("key is required")
	}
	if expiration <= 0 {
		return 0, fmt.Errorf("expiration must be positive")
	}

	luaScript := `
		local current = redis.call("incr", KEYS[1])
		local ttl = redis.call("pttl", KEYS[1])
		if ttl < 0 then
			redis.call("pexpire", KEYS[1], ARGV[1])
		end
		return current
	`
	result, err := r.client.Eval(ctx, luaScript, []string{key}, expiration.Milliseconds()).Result()
	if err != nil {
		return 0, fmt.Errorf("redis increment with expire failed: %w", err)
	}

	count, ok := result.(int64)
	if !ok {
		return 0, fmt.Errorf("unexpected redis response type %T", result)
	}
	return count, nil
}

// Decrement decrements a counter
func (r *RedisService) Decrement(ctx context.Context, key string) (int64, error) {
	if r == nil || r.client == nil {
		return 0, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return 0, fmt.Errorf("key is required")
	}
	return r.client.Decr(ctx, key).Result()
}

// SetWithTTL sets a value with TTL in seconds
func (r *RedisService) SetWithTTL(ctx context.Context, key string, value interface{}, ttlSeconds int) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if ttlSeconds <= 0 {
		return fmt.Errorf("ttl must be positive")
	}
	return r.Set(ctx, key, value, time.Duration(ttlSeconds)*time.Second)
}

// GetOrSet gets value or sets it if not exists
func (r *RedisService) GetOrSet(ctx context.Context, key string, dest interface{}, setter func() (interface{}, error), expiration time.Duration) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if setter == nil {
		return fmt.Errorf("setter is required")
	}
	// Try to get from cache
	err := r.Get(ctx, key, dest)
	if err == nil {
		return nil // Cache hit
	}

	// Cache miss, get from setter
	value, err := setter()
	if err != nil {
		return err
	}

	// Store in cache
	if err := r.Set(ctx, key, value, expiration); err != nil {
		return err
	}

	// Marshal to dest
	jsonValue, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal value: %w", err)
	}
	return json.Unmarshal(jsonValue, dest)
}

// InvalidatePattern deletes all keys matching pattern using SCAN with proper
// pagination and batch deletion. It iterates until the cursor returns to 0,
// ensuring no matching keys are left behind.
func (r *RedisService) InvalidatePattern(ctx context.Context, pattern string) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if pattern == "" {
		return fmt.Errorf("pattern is required")
	}

	const batchSize = 100
	var cursor uint64
	var keys []string
	var firstDelErr error
	deletedCount := 0

	for {
		var err error
		keys, cursor, err = r.client.Scan(ctx, cursor, pattern, batchSize).Result()
		if err != nil {
			return fmt.Errorf("scan failed for pattern %q: %w", pattern, err)
		}

		if len(keys) > 0 {
			if err := r.client.Del(ctx, keys...).Err(); err != nil {
				if firstDelErr == nil {
					firstDelErr = err
				}
				// Continue scanning and deleting remaining keys rather than
				// aborting halfway and leaving the cache partially invalid.
			} else {
				deletedCount += len(keys)
			}
		}

		if cursor == 0 {
			break
		}
	}

	if firstDelErr != nil {
		return fmt.Errorf("failed to delete some keys during pattern invalidation (deleted %d): %w", deletedCount, firstDelErr)
	}
	return nil
}

// SetHash stores a hash
func (r *RedisService) SetHash(ctx context.Context, key string, field string, value interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if field == "" {
		return fmt.Errorf("field is required")
	}
	jsonValue, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return r.client.HSet(ctx, key, field, jsonValue).Err()
}

// GetHash retrieves a hash field
func (r *RedisService) GetHash(ctx context.Context, key string, field string, dest interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if field == "" {
		return fmt.Errorf("field is required")
	}
	val, err := r.client.HGet(ctx, key, field).Result()
	if err != nil {
		return err
	}

	return json.Unmarshal([]byte(val), dest)
}

// GetAllHash retrieves all hash fields
func (r *RedisService) GetAllHash(ctx context.Context, key string) (map[string]string, error) {
	if r == nil || r.client == nil {
		return nil, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	return r.client.HGetAll(ctx, key).Result()
}

// AddToSet adds member to set
func (r *RedisService) AddToSet(ctx context.Context, key string, members ...interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	return r.client.SAdd(ctx, key, members...).Err()
}

// GetSet retrieves all set members
func (r *RedisService) GetSet(ctx context.Context, key string) ([]string, error) {
	if r == nil || r.client == nil {
		return nil, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	return r.client.SMembers(ctx, key).Result()
}

// RemoveFromSet removes member from set
func (r *RedisService) RemoveFromSet(ctx context.Context, key string, members ...interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	return r.client.SRem(ctx, key, members...).Err()
}

// IsInSet checks if member is in set
func (r *RedisService) IsInSet(ctx context.Context, key string, member interface{}) (bool, error) {
	if r == nil || r.client == nil {
		return false, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return false, fmt.Errorf("key is required")
	}
	return r.client.SIsMember(ctx, key, member).Result()
}

// PushToList pushes value to list
func (r *RedisService) PushToList(ctx context.Context, key string, values ...interface{}) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	return r.client.RPush(ctx, key, values...).Err()
}

// PopFromList pops value from list
func (r *RedisService) PopFromList(ctx context.Context, key string) (string, error) {
	if r == nil || r.client == nil {
		return "", fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return "", fmt.Errorf("key is required")
	}
	return r.client.LPop(ctx, key).Result()
}

// GetList retrieves list range
func (r *RedisService) GetList(ctx context.Context, key string, start, stop int64) ([]string, error) {
	if r == nil || r.client == nil {
		return nil, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return nil, fmt.Errorf("key is required")
	}
	return r.client.LRange(ctx, key, start, stop).Result()
}

// SetExpire sets expiration on existing key
func (r *RedisService) SetExpire(ctx context.Context, key string, expiration time.Duration) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return fmt.Errorf("key is required")
	}
	if expiration <= 0 {
		return fmt.Errorf("expiration must be positive")
	}
	return r.client.Expire(ctx, key, expiration).Err()
}

// GetTTL gets remaining TTL
func (r *RedisService) GetTTL(ctx context.Context, key string) (time.Duration, error) {
	if r == nil || r.client == nil {
		return 0, fmt.Errorf("redis is not configured")
	}
	if key == "" {
		return 0, fmt.Errorf("key is required")
	}
	return r.client.TTL(ctx, key).Result()
}

// FlushAll clears all cache (use with caution!)
func (r *RedisService) FlushAll(ctx context.Context) error {
	if r == nil || r.client == nil {
		return fmt.Errorf("redis is not configured")
	}
	return r.client.FlushAll(ctx).Err()
}

// Close closes redis connection
func (r *RedisService) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}

// CacheService provides high-level caching operations
type CacheService struct {
	redis *RedisService
}

func NewCacheService(redis *RedisService) *CacheService {
	return &CacheService{redis: redis}
}

// CacheTemplates caches templates list
func (c *CacheService) CacheTemplates(ctx context.Context, templates interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	return c.redis.Set(ctx, "templates:all", templates, 10*time.Minute)
}

// GetCachedTemplates retrieves cached templates
func (c *CacheService) GetCachedTemplates(ctx context.Context, dest interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	return c.redis.Get(ctx, "templates:all", dest)
}

// InvalidateTemplatesCache invalidates templates cache
func (c *CacheService) InvalidateTemplatesCache(ctx context.Context) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	return c.redis.InvalidatePattern(ctx, "templates:*")
}

// CacheUser caches user data
func (c *CacheService) CacheUser(ctx context.Context, userID uint, user interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("user:%d", userID)
	return c.redis.Set(ctx, key, user, 30*time.Minute)
}

// GetCachedUser retrieves cached user
func (c *CacheService) GetCachedUser(ctx context.Context, userID uint, dest interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("user:%d", userID)
	return c.redis.Get(ctx, key, dest)
}

// InvalidateUserCache invalidates user cache
func (c *CacheService) InvalidateUserCache(ctx context.Context, userID uint) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("user:%d", userID)
	return c.redis.Delete(ctx, key)
}

// RateLimitCheck checks rate limit for user.
// It atomically increments the counter and guarantees a TTL is present,
// preventing keys from persisting forever if an earlier expiration failed.
func (c *CacheService) RateLimitCheck(ctx context.Context, userID uint, limit int, window time.Duration) (bool, error) {
	if c == nil || c.redis == nil {
		return false, fmt.Errorf("cache service is not initialized")
	}
	if limit <= 0 {
		return false, fmt.Errorf("limit must be positive")
	}
	if window <= 0 {
		return false, fmt.Errorf("window must be positive")
	}

	key := fmt.Sprintf("ratelimit:user:%d", userID)

	count, err := c.redis.IncrementWithExpire(ctx, key, window)
	if err != nil {
		return false, err
	}

	return count <= int64(limit), nil
}

// SessionStore stores session data
func (c *CacheService) SessionStore(ctx context.Context, sessionID string, data interface{}, expiration time.Duration) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("session:%s", sessionID)
	return c.redis.Set(ctx, key, data, expiration)
}

// SessionGet retrieves session data
func (c *CacheService) SessionGet(ctx context.Context, sessionID string, dest interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("session:%s", sessionID)
	return c.redis.Get(ctx, key, dest)
}

// SessionDelete deletes session
func (c *CacheService) SessionDelete(ctx context.Context, sessionID string) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("session:%s", sessionID)
	return c.redis.Delete(ctx, key)
}

// CacheStats caches statistics
func (c *CacheService) CacheStats(ctx context.Context, statsType string, data interface{}, expiration time.Duration) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("stats:%s", statsType)
	return c.redis.Set(ctx, key, data, expiration)
}

// GetCachedStats retrieves cached statistics
func (c *CacheService) GetCachedStats(ctx context.Context, statsType string, dest interface{}) error {
	if c == nil || c.redis == nil {
		return fmt.Errorf("cache service is not initialized")
	}
	key := fmt.Sprintf("stats:%s", statsType)
	return c.redis.Get(ctx, key, dest)
}
