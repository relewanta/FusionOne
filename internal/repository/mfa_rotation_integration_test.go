package repository

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"remnawave-fusion/internal/auth"
	"strings"
	"testing"
)

func TestMFARewrapPostgresCAS(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") != "postgres://p008:p008-local-only@postgres:5432/fusion_p008?sslmode=disable&connect_timeout=3" {
		t.Skip("requires isolated P008 scratch database")
	}
	db, r := integrityDB(t)
	ctx := context.Background()
	var id int
	if e := db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('fixture-rotation','fixture-hash','admin','fixture') RETURNING id`).Scan(&id); e != nil {
		t.Fatal(e)
	}
	key := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(v, 32))) }
	old, _ := auth.NewMFAKeyring("v1", map[string]string{"v1": key("a")})
	ring, _ := auth.NewMFAKeyring("v2", map[string]string{"v1": key("a"), "v2": key("b")})
	wrapped, e := old.Encrypt(fmt.Sprint(id), "JBSWY3DPEHPK3PXP")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,$2,true,42)`, id, wrapped); e != nil {
		t.Fatal(e)
	}
	rotated, e := ring.Rewrap(fmt.Sprint(id), wrapped)
	if e != nil {
		t.Fatal(e)
	}
	ok, e := r.RewrapAdminMFA(ctx, id, wrapped, rotated)
	if e != nil || !ok {
		t.Fatal(e)
	}
	ok, e = r.RewrapAdminMFA(ctx, id, wrapped, wrapped)
	if e != nil || ok {
		t.Fatal("stale rewrap overwrote enrollment", e)
	}
	var counter int64
	var enabled bool
	var actual string
	if e = db.QueryRow(`SELECT secret,enabled,last_counter FROM admin_mfa WHERE admin_id=$1`, id).Scan(&actual, &enabled, &counter); e != nil || !enabled || counter != 42 || actual != rotated {
		t.Fatal("rewrap changed counter/enabled", e)
	}
	if _, e = ring.Decrypt(fmt.Sprint(id), actual); e != nil {
		t.Fatal(e)
	}
	var auditCount int
	if e = db.QueryRow(`SELECT count(*) FROM admin_audit_events WHERE method='OFFLINE' AND path='/maintenance/mfa/key-rewrap' AND subject_id=$1`, fmt.Sprint(id)).Scan(&auditCount); e != nil || auditCount != 1 {
		t.Fatal("maintenance audit missing or stale CAS audited", e)
	}
	if _, e = db.Exec(`CREATE FUNCTION reject_mfa_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture audit unavailable'; END $$; CREATE TRIGGER reject_mfa_audit BEFORE INSERT ON admin_audit_events FOR EACH ROW EXECUTE FUNCTION reject_mfa_audit()`); e != nil {
		t.Fatal(e)
	}
	alternative, e := ring.Rewrap(fmt.Sprint(id), actual)
	if e != nil {
		t.Fatal(e)
	}
	ok, e = r.RewrapAdminMFA(ctx, id, actual, alternative)
	if e == nil || ok {
		t.Fatal("audit failure did not reject CAS")
	}
	var after string
	if e = db.QueryRow(`SELECT secret FROM admin_mfa WHERE admin_id=$1`, id).Scan(&after); e != nil || after != actual {
		t.Fatal("audit failure did not roll back MFA change", e)
	}

}
