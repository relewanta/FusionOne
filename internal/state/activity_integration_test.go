package state

import (
	"database/sql"
	_ "github.com/lib/pq"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestActivityClockPostgresUTC(t *testing.T) {
	const dsn = "postgres://p010:p010-local-only@postgres:5432/fusion_p010?sslmode=disable&connect_timeout=3"
	if os.Getenv("INTEGRATION_DATABASE_URL") != dsn || os.Getenv("INTEGRATION_REDIS_ADDR") != "redis:6379" {
		t.Skip("requires fresh P010 scratch database")
	}
	base, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if _, e = base.Exec(`CREATE SCHEMA activity_clock`); e != nil {
		t.Fatal(e)
	}
	defer base.Exec(`DROP SCHEMA activity_clock CASCADE`)
	parsed, _ := url.Parse(dsn)
	q := parsed.Query()
	q.Set("search_path", "activity_clock")
	q.Set("timezone", "Europe/Berlin")
	parsed.RawQuery = q.Encode()
	db, e := sql.Open("postgres", parsed.String())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`CREATE TABLE users(telegram_id bigint PRIMARY KEY,is_active boolean NOT NULL,last_seen_at timestamptz,activity_expires_at timestamptz);INSERT INTO users VALUES(13004,false,NULL,NULL)`); e != nil {
		t.Fatal(e)
	}
	fixed := time.Date(2024, 3, 30, 12, 0, 0, 0, time.UTC) // Crosses the Berlin spring DST boundary.
	sm := New("redis:6379", 1)
	defer sm.Client().Close()
	sm.activityNow = func() time.Time { return fixed }
	sm.MarkActive(db, 13004)
	var seen, expiry time.Time
	var enabled bool
	if e = db.QueryRow(`SELECT last_seen_at,activity_expires_at,is_active FROM users WHERE telegram_id=13004`).Scan(&seen, &expiry, &enabled); e != nil || !seen.Equal(fixed) || !expiry.Equal(fixed.Add(24*time.Hour)) || enabled {
		t.Fatal("activity depends on server timezone/DST or altered access", e)
	}
}
