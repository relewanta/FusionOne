package db

import (
	"database/sql"
	"golang.org/x/crypto/bcrypt"
	"net/url"
	"os"
	"remnawave-fusion/internal/config"
	"strings"
	"testing"
)

func TestBootstrapRejectsBeforeDBAccess(t *testing.T) {
	for _, password := range []string{"", "short", strings.Repeat("x", 73)} {
		if e := seedDefaultAdmin(nil, &config.Config{AdminPassword: password}); e == nil {
			t.Fatal("invalid bootstrap allowed to continue")
		}
	}
}

func TestBootstrapPostgresFailures(t *testing.T) {
	const dsn = "postgres://p008:p008-local-only@postgres:5432/fusion_p008?sslmode=disable&connect_timeout=3"
	if os.Getenv("INTEGRATION_DATABASE_URL") != dsn {
		t.Skip("requires isolated P008 scratch database")
	}
	base, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if _, e = base.Exec(`CREATE SCHEMA bootstrap_p008`); e != nil {
		t.Fatal(e)
	}
	defer base.Exec(`DROP SCHEMA bootstrap_p008 CASCADE`)
	parsed, _ := url.Parse(dsn)
	q := parsed.Query()
	q.Set("search_path", "bootstrap_p008")
	parsed.RawQuery = q.Encode()
	db, e := sql.Open("postgres", parsed.String())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	cfg := &config.Config{AdminPassword: "fixture-bootstrap-password"}
	t.Run("missing_table_fails_visible", func(t *testing.T) {
		if e := seedDefaultAdmin(db, cfg); e == nil {
			t.Fatal("read failure accepted")
		}
	})
	if _, e = db.Exec(`CREATE TABLE admin_users(id serial PRIMARY KEY,login text UNIQUE,password_hash text,role text,name text,created_at timestamptz,CONSTRAINT reject_seed CHECK(login<>'admin'))`); e != nil {
		t.Fatal(e)
	}
	t.Run("insert_failure_fails_visible", func(t *testing.T) {
		if e := seedDefaultAdmin(db, cfg); e == nil {
			t.Fatal("write failure accepted")
		}
	})
	if _, e = db.Exec(`ALTER TABLE admin_users DROP CONSTRAINT reject_seed`); e != nil {
		t.Fatal(e)
	}
	t.Run("fresh_seed_then_idempotent", func(t *testing.T) {
		if e := seedDefaultAdmin(db, cfg); e != nil {
			t.Fatal(e)
		}
		if e := seedDefaultAdmin(db, cfg); e != nil {
			t.Fatal(e)
		}
		var hash string
		var n int
		if e := db.QueryRow(`SELECT count(*) FROM admin_users`).Scan(&n); e != nil || n != 1 {
			t.Fatal(e)
		}
		if e := db.QueryRow(`SELECT password_hash FROM admin_users WHERE login='admin'`).Scan(&hash); e != nil {
			t.Fatal(e)
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(cfg.AdminPassword)) != nil {
			t.Fatal("seed hash mismatch")
		}
	})
}
