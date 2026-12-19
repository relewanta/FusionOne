package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"time"

	"github.com/redis/go-redis/v9"
)

var rateLimitScript = redis.NewScript(`
	local current = redis.call('INCR', KEYS[1])
	if tonumber(current) == 1 then
		redis.call('EXPIRE', KEYS[1], ARGV[1])
	end
	return current
`)

type statePayload struct {
	State string `json:"state"`
	Data  string `json:"data"`
}

type Manager struct {
	activityRetentionDays int
	activityNow           func() time.Time
	client                *redis.Client
}

func New(redisURL string, retentionDays ...int) *Manager {
	client := redis.NewClient(&redis.Options{Addr: redisURL, ContextTimeoutEnabled: true})
	days := 0
	if len(retentionDays) == 1 && retentionDays[0] > 0 && retentionDays[0] <= 106751 {
		days = retentionDays[0]
	}
	return &Manager{client: client, activityRetentionDays: days}
}

// Set сохраняет состояние в Redis в формате JSON
func (m *Manager) Set(tgID int64, state, data string) error {
	if m == nil || m.client == nil {
		return nil
	}
	payload, err := json.Marshal(statePayload{
		State: state,
		Data:  data,
	})
	if err != nil {
		return err
	}
	return m.client.Set(context.Background(), fmt.Sprintf("state:%d", tgID), payload, 15*time.Minute).Err()
}

// Get извлекает и безопасным образом распарсивает JSON состояние пользователя
func (m *Manager) Get(tgID int64) (string, string) {
	if m == nil || m.client == nil {
		return "", ""
	}
	val, err := m.client.Get(context.Background(), fmt.Sprintf("state:%d", tgID)).Result()
	if err != nil || val == "" {
		return "", ""
	}

	var payload statePayload
	if err := json.Unmarshal([]byte(val), &payload); err == nil {
		return payload.State, payload.Data
	}

	return "", ""
}

func (m *Manager) Clear(tgID int64) error {
	if m == nil || m.client == nil {
		return nil
	}
	return m.client.Del(context.Background(), fmt.Sprintf("state:%d", tgID)).Err()
}

// Activity is optional telemetry, never an authorization or delivery decision.
// Without an explicit retention policy it is not collected. Redis is only the
// existing daily write throttle; a failed DB write never sets the throttle.
func (m *Manager) MarkActive(db *sql.DB, tgID int64) {
	if m == nil || db == nil || m.activityRetentionDays <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	key := fmt.Sprintf("activity:v2:%d", tgID)
	if m.client != nil && m.client.Get(ctx, key).Err() == nil {
		return
	}
	var at any
	if m.activityNow != nil {
		v := m.activityNow()
		if v.IsZero() {
			return
		}
		at = v.UTC()
	}
	if _, err := db.ExecContext(ctx, `UPDATE users SET last_seen_at=COALESCE($3::timestamptz,NOW()),activity_expires_at=COALESCE($3::timestamptz,NOW())+$2::bigint*INTERVAL '24 hours' WHERE telegram_id=$1`, tgID, m.activityRetentionDays, at); err != nil {
		return
	}
	if m.client != nil {
		m.client.Set(ctx, key, "1", 24*time.Hour)
	}
}

// IncrementRateLimit выполняет атомарный INCR и EXPIRE через Lua-скрипт в Redis
func (m *Manager) IncrementRateLimit(ip string, limit int, duration time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return m.IncrementRateLimitContext(ctx, ip, limit, duration)
}

func (m *Manager) IncrementRateLimitContext(ctx context.Context, ip string, limit int, duration time.Duration) bool {
	if m == nil || m.client == nil {
		return false
	}
	key := fmt.Sprintf("ratelimit:ip:%s", ip)

	seconds := int(duration.Seconds())
	if seconds < 1 {
		seconds = 1
	}

	res, err := rateLimitScript.Run(ctx, m.client, []string{key}, seconds).Int64()
	if err != nil {
		return false
	}

	return res <= int64(limit)
}

func (m *Manager) Client() *redis.Client {
	if m == nil {
		return nil
	}
	return m.client
}

func AcquireLease(ctx context.Context, client *redis.Client, key string, ttl time.Duration) (func(), bool) {
	if client == nil {
		return func() {}, true
	}
	owner := uuid.NewString()
	ok, err := client.SetNX(ctx, key, owner, ttl).Result()
	if err != nil || !ok {
		return func() {}, false
	}
	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		client.Eval(releaseCtx, `if redis.call('GET',KEYS[1])==ARGV[1] then return redis.call('DEL',KEYS[1]) else return 0 end`, []string{key}, owner)
	}, true
}
func (m *Manager) Lease(ctx context.Context, key string, ttl time.Duration) (func(), bool) {
	return AcquireLease(ctx, m.Client(), "lock:"+key, ttl)
}
