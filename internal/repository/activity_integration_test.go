package repository

import (
	"context"
	"github.com/google/uuid"
	"os"
	"remnawave-fusion/internal/state"
	"testing"
	"time"
)

func TestAccessActivityPostgresSeparationAndExpiry(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") != "postgres://p010:p010-local-only@postgres:5432/fusion_p010?sslmode=disable&connect_timeout=3" || os.Getenv("INTEGRATION_REDIS_ADDR") != "redis:6379" {
		t.Skip("requires fresh P010 PostgreSQL/Redis")
	}
	db, r := integrityDB(t)
	ctx := context.Background()
	user := uuid.MustParse("00000000-0000-0000-0000-000000000013")
	if _, e := db.Exec(`INSERT INTO users(id,telegram_id,access_state,disabled_reason,expire_at,devices_count) VALUES($1,13001,'banned','fixture-ban','2030-01-01Z',3)`, user); e != nil {
		t.Fatal(e)
	}
	sm := state.New("redis:6379", 1)
	defer sm.Client().Close()
	sm.MarkActive(db, 13001)
	var enabled bool
	var access string
	var seen, expiry time.Time
	var deviceCount int
	if e := db.QueryRow(`SELECT is_active,access_state,last_seen_at,activity_expires_at,devices_count FROM users WHERE id=$1`, user).Scan(&enabled, &access, &seen, &expiry, &deviceCount); e != nil || enabled || access != "banned" || deviceCount != 3 || !expiry.Equal(seen.Add(24*time.Hour)) {
		t.Fatal("activity mutated access or missing explicit expiry", e)
	}
	for _, channel := range []string{"telegram", "email"} {
		if e := r.RecordDeliveryState(ctx, user, channel, "unreachable"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := db.Exec(`UPDATE users SET is_active=TRUE WHERE id=$1`, user); e == nil {
		t.Fatal("legacy reactivation accepted")
	}
	unknown := state.New("redis:6379")
	defer unknown.Client().Close()
	other := uuid.MustParse("00000000-0000-0000-0000-000000000014")
	if _, e := db.Exec(`INSERT INTO users(id,telegram_id) VALUES($1,13002)`, other); e != nil {
		t.Fatal(e)
	}
	unknown.MarkActive(db, 13002)
	var count int
	if e := db.QueryRow(`SELECT count(*) FROM users WHERE id=$1 AND last_seen_at IS NOT NULL`, other).Scan(&count); e != nil || count != 0 {
		t.Fatal("unknown retention collected PII", e)
	}
	now := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	if _, e := db.Exec(`UPDATE users SET last_seen_at=$2,activity_expires_at=$3 WHERE id=$1`, user, now.Add(-24*time.Hour), now); e != nil {
		t.Fatal(e)
	}
	if n, e := r.PurgeExpiredActivity(ctx, now.Add(-time.Microsecond)); e != nil || n != 0 {
		t.Fatal("purged before exact deadline", e)
	}
	if n, e := r.PurgeExpiredActivity(ctx, now); e != nil || n != 1 {
		t.Fatal("exact UTC/leap expiry not purged", e)
	}
	if n, e := r.PurgeExpiredActivity(ctx, now); e != nil || n != 0 {
		t.Fatal("purge not idempotent", e)
	}
	if e := db.QueryRow(`SELECT is_active,access_state,devices_count FROM users WHERE id=$1`, user).Scan(&enabled, &access, &deviceCount); e != nil || enabled || access != "banned" || deviceCount != 3 {
		t.Fatal("delivery/purge changed rights", e)
	}
}
