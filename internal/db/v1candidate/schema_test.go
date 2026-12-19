package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
)

const testDSN = "postgres://p007:p007-local-only@postgres:5432/fusion_p007?sslmode=disable&connect_timeout=3"
const userA = "00000000-0000-0000-0000-000000000001"
const userB = "00000000-0000-0000-0000-000000000002"

func id(n int) string { return fmt.Sprintf("10000000-0000-0000-0000-%012d", n) }
func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func reject(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	_, err := db.Exec(q, args...)
	if err == nil {
		t.Fatal("invalid write accepted")
	}
	var p *pq.Error
	if !errors.As(err, &p) {
		t.Fatalf("non-SQL failure: %v", err)
	}
	if !strings.HasPrefix(string(p.Code), "23") && p.Code != "P0001" && p.Code != "22003" {
		t.Fatalf("unexpected SQL error class: %s", p.Code)
	}
}
func order(t *testing.T, db *sql.DB, n int, owner, kind string) {
	t.Helper()
	exec(t, db, `INSERT INTO orders VALUES($1,$2,$3,1,'{"rounding_policy":"half_up","scope":"synthetic_only"}',repeat('a',64),101,'RUB','2024-03-01Z',1,'web','draft','{}','2024-02-28Z')`, id(n), owner, kind)
}
func paid(t *testing.T, db *sql.DB, n int, owner string) {
	t.Helper()
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal')`, id(n+1000), id(n), owner, id(n))
	exec(t, db, `INSERT INTO financial_events VALUES($1,$2,$3,$4,'paid',101,'RUB',$5,'{"scope":"synthetic_only"}','fixture','2024-02-28Z','2024-02-28 00:01Z','2024-02-28 00:02Z')`, id(n+2000), id(n), owner, id(n+1000), id(n))
}
func period(t *testing.T, db *sql.DB, n int, owner, start, end, state string) {
	t.Helper()
	exec(t, db, `INSERT INTO access_periods(id,user_id,source_kind,source_ref,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,anchor_version,revision,state) VALUES($1,$2,'operator',$3,'fixture','synthetic',1,'{}','fixture',1,3,0,$4,$5,1,1,$6)`, id(n), owner, id(n), start, end, state)
}

// Force two independent transactions to overlap at a real PostgreSQL lock.
// The timeout below is only a test watchdog, never a business processing bound.
func runTwo(t *testing.T, db *sql.DB, q string, args1, args2 []any) {
	t.Helper()
	ctx := context.Background()
	first, e := db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	second, e := db.BeginTx(ctx, nil)
	if e != nil {
		first.Rollback()
		t.Fatal(e)
	}
	defer func() { first.Rollback(); second.Rollback() }()
	var pid int
	if e = second.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); e != nil {
		t.Fatal(e)
	}
	if _, e = first.Exec(q, args1...); e != nil {
		t.Fatal(e)
	}
	out := make(chan error, 1)
	go func() { _, e := second.Exec(q, args2...); out <- e }()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		var blocked bool
		if e = db.QueryRow(`SELECT COALESCE((SELECT wait_event_type='Lock' FROM pg_stat_activity WHERE pid=$1),false)`, pid).Scan(&blocked); e != nil {
			t.Fatal(e)
		}
		if blocked {
			break
		}
		select {
		case e := <-out:
			t.Fatalf("second write did not wait for first transaction: %v", e)
		case <-deadline.C:
			t.Fatal("lock observation watchdog expired")
		case <-poll.C:
		}
	}
	if e = first.Commit(); e != nil {
		t.Fatal(e)
	}
	e = <-out
	var p *pq.Error
	if !errors.As(e, &p) || (!strings.HasPrefix(string(p.Code), "23") && p.Code != "P0001") {
		t.Fatalf("expected SQL constraint rejection after lock, got %v", e)
	}
}

func TestFingerprintSource(t *testing.T) {
	if len(Fingerprint()) != 64 || Fingerprint() != Fingerprint() {
		t.Fatal("unstable fingerprint")
	}
	for _, term := range []string{"tstzrange(starts_at,ends_at,'[)')", "source_order", "due_at", "restore_epoch", "one_open_remote_write"} {
		if !strings.Contains(schemaSQL, term) {
			t.Fatal("missing invariant", term)
		}
	}
}
func TestPostgresCandidate(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("requires isolated disposable P007 database")
	}
	if os.Getenv("INTEGRATION_DATABASE_URL") != testDSN || os.Getenv("P007_LAB_SCOPE") != "disposable-scratch" {
		t.Fatal("refusing nonfixture database/scope")
	}
	db, err := sql.Open("postgres", testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	ctx := context.Background()
	t.Run("fresh_install_and_repeat_refusal", func(t *testing.T) {
		if err := InstallFresh(ctx, db); err != nil {
			t.Fatal(err)
		}
		if err := Verify(ctx, db, Fingerprint()); err != nil {
			t.Fatal(err)
		}
		if err := InstallFresh(ctx, db); err == nil || err.Error() != "fresh_database_required" {
			t.Fatal("nonempty database accepted", err)
		}
	})
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1),($2,'enabled',1)`, userA, userB)
	order(t, db, 10, userA, "ordinary_period")
	paid(t, db, 10, userA)
	order(t, db, 11, userB, "ordinary_period")
	paid(t, db, 11, userB)
	order(t, db, 12, userA, "ordinary_period")
	t.Run("money_currency_status_owner_constraints", func(t *testing.T) {
		cases := []string{
			`INSERT INTO orders SELECT '10000000-0000-0000-0000-000000000013',user_id,kind,schema_version,snapshot,snapshot_hash,-1,currency,valid_until,account_revision,channel,status,allowed_actions,created_at FROM orders LIMIT 1`,
			`INSERT INTO orders SELECT '10000000-0000-0000-0000-000000000013',user_id,kind,schema_version,snapshot,snapshot_hash,0,currency,valid_until,account_revision,channel,status,allowed_actions,created_at FROM orders LIMIT 1`,
			`INSERT INTO orders SELECT '10000000-0000-0000-0000-000000000013',user_id,kind,schema_version,snapshot,snapshot_hash,9007199254740992,currency,valid_until,account_revision,channel,status,allowed_actions,created_at FROM orders LIMIT 1`,
			`UPDATE orders SET status='unrecognised'`, `UPDATE orders SET currency='USD'`, `UPDATE orders SET snapshot='{}'`,
			`INSERT INTO bypass_packages VALUES('10000000-0000-0000-0000-000000000090',-1,1,'RUB','draft',1,'half_up',0,'["10000000-0000-0000-0000-000000000091"]')`,
		}
		for i, q := range cases {
			t.Run(fmt.Sprint(i), func(t *testing.T) { reject(t, db, q) })
		}
		reject(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context) VALUES($1,$2,$3,'fixture','fixture','creating',jsonb_build_object('version',1,'order_id',$2::uuid,'owner_id',$3::uuid))`, id(100), id(10), userB)
		exec(t, db, `UPDATE orders SET status='pending' WHERE id=$1`, id(10))
		reject(t, db, `UPDATE financial_events SET amount_minor=102`)
	})
	t.Run("snapshot_policy_required_and_paid_amount_exact", func(t *testing.T) {
		reject(t, db, `INSERT INTO orders SELECT $1,user_id,kind,schema_version,'{}',snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at FROM orders WHERE id=$2`, id(14), id(10))
		reject(t, db, `INSERT INTO orders SELECT $1,user_id,kind,schema_version,'{"rounding_policy":"default"}',snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at FROM orders WHERE id=$2`, id(14), id(10))
		exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state) VALUES($1,$2,$3,'fixture','fixture','terminal')`, id(1012), id(12), userA)
		reject(t, db, `INSERT INTO financial_events VALUES($1,$2,$3,$4,'paid',100,'RUB','mismatch','{"scope":"synthetic_only"}','fixture','2024-02-28Z','2024-02-28Z','2024-02-28Z')`, id(2012), id(12), userA, id(1012))
	})
	t.Run("UTC_plus_seven_preserves_instant", func(t *testing.T) {
		conn, e := db.Conn(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer conn.Close()
		if _, e = conn.ExecContext(ctx, `SET TIME ZONE 'Asia/Bangkok'`); e != nil {
			t.Fatal(e)
		}
		var v time.Time
		if e = conn.QueryRowContext(ctx, `SELECT created_at FROM orders WHERE id=$1`, id(10)).Scan(&v); e != nil {
			t.Fatal(e)
		}
		if !v.Equal(time.Date(2024, 2, 28, 0, 0, 0, 0, time.UTC)) {
			t.Fatal(v)
		}
		var same bool
		if e = conn.QueryRowContext(ctx, `SELECT NOW()=CURRENT_TIMESTAMP`).Scan(&same); e != nil || !same {
			t.Fatal(e)
		}
		_, _ = conn.ExecContext(ctx, `SET TIME ZONE 'UTC'`)
	})
	t.Run("half_open_leap_midnight_pending_cancelled", func(t *testing.T) {
		period(t, db, 20, userA, "2024-02-28Z", "2024-02-29Z", "active")
		period(t, db, 21, userA, "2024-02-29Z", "2024-03-01Z", "future")
		period(t, db, 22, userA, "2024-02-28Z", "2024-03-01Z", "cancelled")
		period(t, db, 23, userB, "2024-02-28Z", "2024-03-01Z", "pending_activation")
		reject(t, db, `UPDATE access_periods SET state='future' WHERE id=$1`, id(22))
		reject(t, db, `UPDATE access_periods SET ends_at=starts_at WHERE id=$1`, id(20))
		reject(t, db, `UPDATE access_periods SET starts_at='2024-02-28Z' WHERE id=$1`, id(21))
		reject(t, db, `UPDATE access_periods SET ends_at='infinity' WHERE id=$1`, id(20))
	})
	t.Run("concurrent_overlapping_periods", func(t *testing.T) {
		runTwo(t, db, `INSERT INTO access_periods(id,user_id,source_kind,source_ref,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,anchor_version,revision,state) VALUES($1,$2,'trial',$3,'fixture','synthetic',1,'{}','fixture',1,3,0,'2025-01-01Z','2025-01-02Z',1,1,'future')`, []any{id(30), userA, id(30)}, []any{id(31), userA, id(31)})
	})
	t.Run("paid_nonpaid_provenance", func(t *testing.T) {
		base := `INSERT INTO access_periods(id,user_id,source_kind,source_ref,source_order,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,anchor_version,revision,state) VALUES($1,$2,$3,$4,$5,'fixture','synthetic',1,'{}','fixture',1,3,$6,'2026-01-01Z','2026-01-02Z',1,1,'future')`
		reject(t, db, base, id(40), userA, "paid", "missing", nil, 0)
		reject(t, db, base, id(40), userA, "trial", "fake-payment", id(10), 0)
		reject(t, db, base, id(40), userA, "paid", "foreign", id(11), 0)
		reject(t, db, base, id(40), userA, "paid", "unpaid", id(12), 0)
		reject(t, db, base, id(40), userA, "operator", "free-seat", nil, 1)
		exec(t, db, base, id(40), userA, "paid", "paid-10", id(10), 1)
		reject(t, db, base, id(41), userA, "paid", "paid-10-repeat", id(10), 1)
		reject(t, db, `UPDATE access_periods SET source_ref='changed' WHERE id=$1`, id(40))
	})
	t.Run("bounded_unused_adjustment_and_replay", func(t *testing.T) {
		q := `INSERT INTO entitlement_adjustments(command_id,period_id,user_id,old_end,new_end,as_of,expected_revision,actor,reason) VALUES($1,$2,$3,'2024-02-29Z',$4,'2024-02-28 12:00Z',1,'fixture','synthetic')`
		reject(t, db, q, id(50), id(20), userA, "2024-02-28 11:00Z")
		reject(t, db, q, id(50), id(20), userB, "2024-02-28 18:00Z")
		exec(t, db, q, id(50), id(20), userA, "2024-02-28 18:00Z")
		reject(t, db, q, id(50), id(20), userA, "2024-02-28 18:00Z")
		reject(t, db, q, id(51), id(20), userA, "2024-02-28 17:00Z")
	})
	t.Run("refunds_serialized_to_paid_bound", func(t *testing.T) {
		q := `INSERT INTO refund_requests VALUES($1,$2,$3,$4,60,$5,NULL,'fixture','synthetic','requested')`
		runTwo(t, db, q, []any{id(60), id(2010), id(10), userA, id(60)}, []any{id(61), id(2010), id(10), userA, id(61)})
	})
	t.Run("paid_extension_bounds_and_cross_owner", func(t *testing.T) {
		order(t, db, 15, userA, "device_extension")
		paid(t, db, 15, userA)
		q := `INSERT INTO device_extensions VALUES($1,$2,$3,$4,1,$5,$6,1,'active')`
		reject(t, db, q, id(62), id(15), userB, id(21), "2024-02-29Z", "2024-03-01Z")
		reject(t, db, q, id(62), id(15), userA, id(21), "2024-02-28Z", "2024-03-01Z")
		exec(t, db, q, id(62), id(15), userA, id(21), "2024-02-29Z", "2024-03-01Z")
		reject(t, db, `UPDATE access_periods SET ends_at='2024-02-29 12:00Z' WHERE id=$1`, id(21))
	})
	t.Run("provider_scope_uniqueness", func(t *testing.T) {
		exec(t, db, `INSERT INTO payment_attempts VALUES($1,$2,$3,'fixture','other-merchant',$4,'terminal',NULL,NULL)`, id(101), id(10), userA, id(10))
		reject(t, db, `INSERT INTO payment_attempts VALUES($1,$2,$3,'fixture','fixture',$4,'terminal',NULL,NULL)`, id(102), id(10), userA, id(10))
	})
	t.Run("due_cursor_unknown_epoch_and_bytes", func(t *testing.T) {
		exec(t, db, `INSERT INTO account_entitlement_projection VALUES($1,'2024-03-01Z','2024-03-01Z','fixture',1,'2024-03-01Z',3)`, userA)
		reject(t, db, `UPDATE account_entitlement_projection SET due_at=NULL`)
		exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,true,NULL,1)`, id(70))
		exec(t, db, `INSERT INTO remote_identities VALUES($1,$2,'ordinary',1,'fixture-ordinary','current')`, id(71), userA)
		exec(t, db, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase) VALUES($1,$2,$3,1,1,'{}','unknown')`, id(72), id(71), id(70))
		reject(t, db, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase) VALUES($1,$2,$3,1,2,'{}','inflight')`, id(73), id(71), id(70))
		reject(t, db, `UPDATE vpn_write_attempts SET phase='terminal'`)
		reject(t, db, `INSERT INTO bypass_accounts(user_id,remote_identity,credited_bytes,billable_used_bytes,raw_highwater,counter_offset,counter_epoch,quota_generation,applied_state) VALUES($1,NULL,-1,0,0,0,1,0,'paused')`, userA)
		exec(t, db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,source_order,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','fixture-grant',NULL,100,70,0,'fixture','synthetic')`, id(74), userA)
		reject(t, db, `INSERT INTO traffic_adjustments VALUES($1,$2,$3,-31,'fixture','synthetic','{}',NOW())`, id(75), id(74), userA)
		exec(t, db, `UPDATE bypass_grants SET refunded_unused_bytes=30 WHERE id=$1`, id(74))
		exec(t, db, `INSERT INTO traffic_adjustments VALUES($1,$2,$3,-30,'fixture','synthetic','{}',NOW())`, id(75), id(74), userA)
		reject(t, db, `INSERT INTO traffic_adjustments VALUES($1,$2,$3,-1,'fixture','synthetic','{}',NOW())`, id(76), id(74), userA)
	})
	t.Run("fingerprint_rejects_wrong_version_and_schema_drift", func(t *testing.T) {
		if Verify(ctx, db, "wrong") == nil {
			t.Fatal("wrong fingerprint accepted")
		}
		exec(t, db, `ALTER TABLE users ADD COLUMN unexpected text`)
		if Verify(ctx, db, Fingerprint()) == nil {
			t.Fatal("catalog drift accepted")
		}
		exec(t, db, `ALTER TABLE users DROP COLUMN unexpected`)
		if err := Verify(ctx, db, Fingerprint()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("least_privilege_runtime_worker_backup", func(t *testing.T) {
		exec(t, db, RolesSQL)
		var unownedSequences int
		if e := db.QueryRow(`SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='S' AND pg_get_userbyid(c.relowner)<>'fusion_migration'`).Scan(&unownedSequences); e != nil || unownedSequences != 0 {
			t.Fatal("migration role must own every canonical sequence", e, unownedSequences)
		}
		exec(t, db, `CREATE ROLE p007_runtime LOGIN PASSWORD 'p007-runtime-local-only' IN ROLE fusion_runtime; CREATE ROLE p007_backup LOGIN PASSWORD 'p007-backup-local-only' IN ROLE fusion_backup`)
		r, e := sql.Open("postgres", strings.Replace(testDSN, "p007:p007-local-only", "p007_runtime:p007-runtime-local-only", 1))
		if e != nil {
			t.Fatal(e)
		}
		defer r.Close()
		exec(t, r, `UPDATE orders SET status='access_pending' WHERE id=$1`, id(10))
		exec(t, r, `INSERT INTO admin_audit VALUES($1,'fixture','synthetic','worker','{}',NOW())`, id(80))
		for _, q := range []string{`CREATE TABLE forbidden(id int)`, `CREATE SCHEMA forbidden`, `CREATE TEMP TABLE forbidden(id int)`, `ALTER TABLE users ADD COLUMN forbidden text`, `DROP TABLE users CASCADE`, `TRUNCATE orders CASCADE`, `SET ROLE fusion_migration`, `SELECT rolpassword FROM pg_authid`, `UPDATE schema_fingerprint SET source_hash='forged'`} {
			if _, e := r.Exec(q); e == nil {
				t.Fatal("runtime privileged operation accepted", q)
			} else {
				var denied *pq.Error
				if !errors.As(e, &denied) || denied.Code != "42501" {
					t.Fatalf("expected insufficient_privilege, got %v", e)
				}
			}
		}
		var privileged bool
		if e = r.QueryRow(`SELECT rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&privileged); e != nil || privileged {
			t.Fatal("runtime privileged", e)
		}
		b, e := sql.Open("postgres", strings.Replace(testDSN, "p007:p007-local-only", "p007_backup:p007-backup-local-only", 1))
		if e != nil {
			t.Fatal(e)
		}
		defer b.Close()
		var n int
		if e = b.QueryRow(`SELECT count(*) FROM orders`).Scan(&n); e != nil || n == 0 {
			t.Fatal(e)
		}
		if _, e = b.Exec(`UPDATE orders SET status='failed'`); e == nil {
			t.Fatal("backup can mutate")
		} else {
			var denied *pq.Error
			if !errors.As(e, &denied) || denied.Code != "42501" {
				t.Fatalf("backup rejection must be insufficient_privilege: %v", e)
			}
		}
		// Catalog structure remains unchanged by role changes. Full backup/restore is exercised by the lab controller.
		if e = Verify(ctx, db, Fingerprint()); e != nil {
			t.Fatal(e)
		}
	})
}

// TestPostgresCandidateRepeatVerification is read-only. The bootstrap test is
// intentionally one-shot on a fresh fixture; repeated runner invocations use
// this check rather than replaying writes into an already initialized DB.
func TestPostgresCandidateRepeatVerification(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("requires existing disposable P007 candidate database")
	}
	if os.Getenv("INTEGRATION_DATABASE_URL") != testDSN || os.Getenv("P007_LAB_SCOPE") != "disposable-scratch" {
		t.Fatal("refusing nonfixture database/scope")
	}
	db, err := sql.Open("postgres", testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Verify(context.Background(), db, Fingerprint()); err != nil {
		t.Fatal(err)
	}
	var phase, owner string
	var held bool
	if err := db.QueryRow(`SELECT (SELECT phase FROM vpn_write_attempts WHERE id=$1), (SELECT recovery_hold FROM security_recovery_state WHERE singleton), (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.orders'::regclass)`, id(72)).Scan(&phase, &held, &owner); err != nil {
		t.Fatal(err)
	}
	if phase != "unknown" || !held || owner != "fusion_migration" {
		t.Fatalf("candidate snapshot invariants not present: phase=%s held=%v owner=%s", phase, held, owner)
	}
}
