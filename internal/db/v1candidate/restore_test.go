package v1candidate

import (
	"context"
	"database/sql"
	"os"
	"testing"
)

func TestPostgresRestoredCandidate(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("only isolated P007 restored scratch database")
	}
	if os.Getenv("INTEGRATION_DATABASE_URL") != "postgres://p007:p007-local-only@postgres:5432/fusion_p007_restore?sslmode=disable&connect_timeout=3" || os.Getenv("P007_LAB_SCOPE") != "disposable-scratch" {
		t.Fatal("refusing nonfixture restore DSN/scope")
	}
	db, e := sql.Open("postgres", os.Getenv("INTEGRATION_DATABASE_URL"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if e = Verify(context.Background(), db, Fingerprint()); e != nil {
		t.Fatal(e)
	}
	var phase string
	if e = db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, id(72)).Scan(&phase); e != nil || phase != "unknown" {
		t.Fatal("restore lost unknown barrier", e)
	}
	var hold bool
	if e = db.QueryRow(`SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&hold); e != nil || !hold {
		t.Fatal("unsafe recovery hold", e)
	}
	var owner string
	if e = db.QueryRow(`SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.orders'::regclass`).Scan(&owner); e != nil || owner != "fusion_migration" {
		t.Fatal("restore ownership", e)
	}
}
