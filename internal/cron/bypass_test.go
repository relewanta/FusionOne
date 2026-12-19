package cron

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strings"
	"sync"
	"testing"
	"time"
)

func cronBypassTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := "cron_bypass_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = base.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = base.Close() })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	q := parsed.Query()
	q.Set("search_path", schema+",public")
	parsed.RawQuery = q.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(20)
	t.Cleanup(func() { _ = db.Close() })
	files, err := filepath.Glob("../db/migrations/*.sql")
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, file)
	}
	return db
}

// Real PostgreSQL pagination with bounded simulated panel I/O.
type sweepBypass struct {
	service.IBypassService
	mu                    sync.Mutex
	calls                 map[uuid.UUID]int
	inFlight, maxInFlight int
	fail                  uuid.UUID
	started               chan struct{}
	notificationStarted   chan struct{}
	releaseNotifications  chan struct{}
}

func (s *sweepBypass) Sync(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	s.calls[id]++
	s.inFlight++
	s.maxInFlight = max(s.maxInFlight, s.inFlight)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.inFlight--; s.mu.Unlock() }()
	if s.started != nil {
		select {
		case s.started <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Millisecond):
	}
	if id == s.fail {
		return errors.New("one panel account failed")
	}
	return nil
}
func (s *sweepBypass) DeliverExhaustionNotifications(ctx context.Context) error {
	if s.notificationStarted != nil {
		select {
		case s.notificationStarted <- struct{}{}:
		default:
		}
	}
	if s.releaseNotifications != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.releaseNotifications:
		}
	}
	return nil
}
func TestPostgresBypassSweepVisitsAllPagesWithoutStarvation(t *testing.T) {
	db := cronBypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	_, err := db.Exec(`INSERT INTO users(id,is_active,expire_at) SELECT gen_random_uuid(),TRUE,NOW()+INTERVAL '1 day' FROM generate_series(1,451)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO bypass_accounts(user_id,vpn_username,short_uuid,purchased_bytes,used_bytes,dirty)
 SELECT id,'bp_'||id::TEXT,'short_'||id::TEXT,100,0,FALSE FROM users`)
	require.NoError(t, err)
	var failed, exhausted, expired, changedExpired uuid.UUID
	require.NoError(t, db.QueryRow("SELECT user_id FROM bypass_accounts ORDER BY user_id LIMIT 1").Scan(&failed))
	require.NoError(t, db.QueryRow("SELECT user_id FROM bypass_accounts WHERE user_id<>$1 LIMIT 1", failed).Scan(&exhausted))
	_, err = db.Exec("UPDATE bypass_accounts SET used_bytes=purchased_bytes WHERE user_id=$1", exhausted)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow("SELECT id FROM users WHERE id NOT IN ($1,$2) LIMIT 1", failed, exhausted).Scan(&expired))
	_, err = db.Exec("UPDATE users SET expire_at=NOW()-INTERVAL '1 day' WHERE id=$1", expired)
	require.NoError(t, err)
	_, err = db.Exec("UPDATE bypass_accounts SET dirty=FALSE WHERE user_id=$1", expired)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow("SELECT id FROM users WHERE id NOT IN ($1,$2,$3) LIMIT 1", failed, exhausted, expired).Scan(&changedExpired))
	_, err = db.Exec("UPDATE users SET expire_at=NOW()-INTERVAL '1 day' WHERE id=$1", changedExpired)
	require.NoError(t, err)
	fake := &sweepBypass{calls: map[uuid.UUID]int{}, fail: failed}
	require.NoError(t, syncBypassAccounts(ctx, repo, fake))
	require.Len(t, fake.calls, 449, "A sweep must continue past both the 200th and 400th accounts")
	for _, n := range fake.calls {
		require.Equal(t, 1, n)
	}
	require.Equal(t, 0, fake.calls[exhausted])
	require.Equal(t, 0, fake.calls[expired])
	require.Equal(t, 1, fake.calls[changedExpired], "Changed expired accounts still need their projection disabled")
	require.Greater(t, fake.maxInFlight, 1)
	require.LessOrEqual(t, fake.maxInFlight, bypassSyncWorkers)
	require.NoError(t, syncBypassAccounts(ctx, repo, fake))
	require.Equal(t, 1, fake.calls[failed], "The attempt cutoff prevents a failing account from being selected in a loop")
	_, err = db.Exec("UPDATE bypass_accounts SET sync_attempted_at=NOW()-INTERVAL '11 seconds' WHERE user_id=$1", failed)
	require.NoError(t, err)
	require.NoError(t, syncBypassAccounts(ctx, repo, fake))
	require.Equal(t, 2, fake.calls[failed], "An outage is retried after the short interval")
}
func TestPostgresBypassNotificationLatencyDoesNotBlockEnforcement(t *testing.T) {
	db := cronBypassTestDB(t)
	repo := repository.New(db)
	id := uuid.New()
	_, err := db.Exec("INSERT INTO users(id,is_active,expire_at)VALUES($1,TRUE,NOW()+INTERVAL '1 day')", id)
	require.NoError(t, err)
	require.NoError(t, repo.Bypass.EnsureAccount(context.Background(), id, "test-short"))
	fake := &sweepBypass{calls: map[uuid.UUID]int{}, started: make(chan struct{}, 1), notificationStarted: make(chan struct{}, 1), releaseNotifications: make(chan struct{})}
	scheduler := NewScheduler(nil, repo, &service.Services{Bypass: fake}, nil, nil)
	notifyDone, syncDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(notifyDone); scheduler.bypassLoop(true) }()
	go func() { defer close(syncDone); scheduler.bypassLoop(false) }()
	defer func() { scheduler.Stop(); close(fake.releaseNotifications); <-notifyDone; <-syncDone }()
	select {
	case <-fake.notificationStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Notification loop did not start")
	}
	select {
	case <-fake.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Quota enforcement waited for blocked Telegram delivery")
	}
}
func TestBypassLeaseDoesNotReleaseNewOwner(t *testing.T) {
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	s := NewScheduler(nil, nil, nil, client, nil)
	key := "bypass_test_" + uuid.NewString()
	ctx := context.Background()
	redisKey := "cron_lock:" + key
	defer client.Del(ctx, redisKey)
	s.withBypassLease(ctx, key, func() {
		require.NoError(t, client.Del(ctx, redisKey).Err())
		require.NoError(t, client.Set(ctx, redisKey, "new-owner", time.Minute).Err())
	})
	value, err := client.Get(ctx, redisKey).Result()
	require.NoError(t, err)
	require.Equal(t, "new-owner", value)
	called := false
	s.withBypassLease(ctx, key, func() { called = true })
	require.False(t, called, "Another replica's lease excludes duplicate sweeps")
}
