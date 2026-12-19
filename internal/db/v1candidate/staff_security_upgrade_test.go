package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"github.com/lib/pq"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func staffUpgradeDB(t *testing.T, legacy bool, prefix ...string) *sql.DB {
	t.Helper()
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned SQL fixture required")
	}
	require.Equal(t, catalogDSN, os.Getenv("INTEGRATION_DATABASE_URL"))
	admin, err := sql.Open("postgres", catalogDSN)
	require.NoError(t, err)
	base := "fusion_r1_test_staff_"
	if len(prefix) > 0 {
		base = prefix[0]
	}
	name := base + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		_, err := admin.Exec(`DROP DATABASE ` + name)
		require.NoError(t, err)
		require.NoError(t, admin.Close())
	})
	if !legacy {
		require.NoError(t, InstallFresh(t.Context(), db))
		return db
	}
	_, err = db.Exec(schemaSQL)
	require.NoError(t, err)
	h, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	old := sha256.Sum256([]byte(schemaSQL))
	_, err = db.Exec(`INSERT INTO schema_fingerprint VALUES(true,1,$1,$2)`, hex.EncodeToString(old[:]), h)
	require.NoError(t, err)
	return db
}
func TestStaffSecurityUpgradeSQLHeldExactSourcePreservesDataConcurrentReplay(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,3)`, id(91001))
	exec(t, db, `INSERT INTO admin_users(login,password_hash,role) VALUES('staff-upgrade','fixture-unchanged-hash','admin')`)
	exec(t, db, `INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) SELECT id,'fixture-existing-ciphertext',true,42 FROM admin_users`)
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); out <- UpgradeStaffSecurityTEST(context.Background(), db) }()
	}
	wg.Wait()
	close(out)
	for err := range out {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var held bool
	var rev int
	var epoch, hash string
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,revision,restore_epoch::text FROM security_recovery_state`).Scan(&held, &rev, &epoch))
	require.True(t, held)
	require.Equal(t, 3, rev)
	require.Equal(t, id(91001), epoch)
	require.NoError(t, db.QueryRow(`SELECT password_hash FROM admin_users`).Scan(&hash))
	require.Equal(t, "fixture-unchanged-hash", hash)
	var stamp int64
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM admin_users`).Scan(&stamp))
	require.Positive(t, stamp)
	var cipher string
	var enabled bool
	var counter int64
	require.NoError(t, db.QueryRow(`SELECT secret,enabled,last_counter FROM admin_mfa`).Scan(&cipher, &enabled, &counter))
	require.Equal(t, "fixture-existing-ciphertext", cipher)
	require.True(t, enabled)
	require.EqualValues(t, 42, counter)
}
func TestStaffSecurityUpgradeSQLRejectsReleasedDriftAndUnknownSource(t *testing.T) {
	for _, variant := range []string{"released", "drift", "source", "namespace"} {
		t.Run(variant, func(t *testing.T) {
			var db *sql.DB
			if variant == "namespace" {
				db = staffUpgradeDB(t, true, "p248_owned_other_")
			} else {
				db = staffUpgradeDB(t, true)
			}
			exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,1)`, id(91002))
			switch variant {
			case "released":
				exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()`)
			case "drift":
				exec(t, db, `ALTER TABLE admin_users ADD COLUMN unexpected boolean`)
			case "source":
				exec(t, db, `UPDATE schema_fingerprint SET source_hash=repeat('f',64)`)
			}
			require.Error(t, UpgradeStaffSecurityTEST(t.Context(), db))
			var count int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_name='admin_users' AND column_name='owner_revision'`).Scan(&count))
			require.Zero(t, count)
		})
	}
}
func TestStaffSecurityFreshSQLRevisionABAOTPDoesNotAdvanceAndAuditImmutable(t *testing.T) {
	db := staffUpgradeDB(t, false)
	var admin int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('staff-fresh','fixture-hash','admin') RETURNING id`).Scan(&admin))
	var a, b, c int64
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM admin_users WHERE id=$1`, admin).Scan(&a))
	exec(t, db, `INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) VALUES($1,'fixture-encrypted',true,1)`, admin)
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM admin_users WHERE id=$1`, admin).Scan(&b))
	require.Greater(t, b, a)
	exec(t, db, `UPDATE admin_mfa SET last_counter=2 WHERE admin_id=$1`, admin)
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM admin_users WHERE id=$1`, admin).Scan(&c))
	require.Equal(t, b, c)
	exec(t, db, `UPDATE admin_users SET name='A' WHERE id=$1`, admin)
	exec(t, db, `UPDATE admin_users SET name='' WHERE id=$1`, admin)
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM admin_users WHERE id=$1`, admin).Scan(&c))
	require.Greater(t, c, b)
	exec(t, db, `INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields) VALUES($1,'staff_security',$2,'update','security_setup_mfa','1','2','[]')`, admin, strconv.Itoa(admin))
	reject(t, db, `DELETE FROM owner_domain_audit`)
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
}

func TestStaffSecurityUpgradeSQLRuntimeWriterAndReaderPerimeter(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned SQL fixture required")
	}
	require.Equal(t, catalogDSN, os.Getenv("INTEGRATION_DATABASE_URL"))
	root, err := sql.Open("postgres", catalogDSN)
	require.NoError(t, err)
	rw := "p248_rw_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ro := "p248_ro_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = root.Exec(`CREATE ROLE ` + pq.QuoteIdentifier(rw) + ` NOLOGIN; CREATE ROLE ` + pq.QuoteIdentifier(ro) + ` NOLOGIN`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err = root.Exec(`REVOKE fusion_runtime FROM ` + pq.QuoteIdentifier(rw) + `; REVOKE fusion_backup FROM ` + pq.QuoteIdentifier(ro))
		require.NoError(t, err)
		_, err := root.Exec(`DROP ROLE ` + pq.QuoteIdentifier(rw) + `;DROP ROLE ` + pq.QuoteIdentifier(ro))
		require.NoError(t, err)
		require.NoError(t, root.Close())
	})
	db := staffUpgradeDB(t, true)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,1)`, id(91003))
	exec(t, db, `INSERT INTO admin_users(login,password_hash,role) VALUES('runtime-roles','fixture-hash','admin')`)
	exec(t, db, `GRANT SELECT ON ALL TABLES IN SCHEMA public TO `+pq.QuoteIdentifier(rw)+`,`+pq.QuoteIdentifier(ro))
	exec(t, db, `GRANT UPDATE ON TABLE admin_users TO `+pq.QuoteIdentifier(rw))
	require.NoError(t, UpgradeStaffSecurityTEST(t.Context(), db))
	exec(t, db, RolesSQL)
	exec(t, db, `GRANT fusion_runtime TO `+pq.QuoteIdentifier(rw)+`; GRANT fusion_backup TO `+pq.QuoteIdentifier(ro))
	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer conn.Close()
	defer func() { _, err := conn.ExecContext(context.Background(), `RESET ROLE`); require.NoError(t, err) }()
	_, err = conn.ExecContext(t.Context(), `SET ROLE `+pq.QuoteIdentifier(rw))
	require.NoError(t, err)
	got, err := catalogHash(t.Context(), conn)
	require.NoError(t, err)
	var stored string
	require.NoError(t, conn.QueryRowContext(t.Context(), `SELECT catalog_hash FROM schema_fingerprint`).Scan(&stored))
	require.Equal(t, stored, got, "new table remains visible to existing runtime reader")
	_, err = conn.ExecContext(t.Context(), `INSERT INTO finance_settings(revision,effective_at,platega_fee_bps,expenses,actor) VALUES(1,clock_timestamp(),700,'[]','fixture')`)
	require.NoError(t, err, "existing staff writer retains finance settings INSERT")
	_, err = conn.ExecContext(t.Context(), `UPDATE admin_users SET owner_revision=owner_revision WHERE login='runtime-roles'`)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), `INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields) VALUES(1,'staff_security','1','update','security_setup_mfa','1','2','[]')`)
	require.NoError(t, err)
	_, err = conn.ExecContext(t.Context(), `SET ROLE `+pq.QuoteIdentifier(ro))
	require.NoError(t, err)
	var count int
	require.NoError(t, conn.QueryRowContext(t.Context(), `SELECT count(*) FROM owner_domain_audit`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, conn.QueryRowContext(t.Context(), `SELECT count(*) FROM finance_settings`).Scan(&count))
	require.Equal(t, 1, count)
	_, err = conn.ExecContext(t.Context(), `INSERT INTO finance_settings(revision,effective_at,platega_fee_bps,expenses,actor) VALUES(2,clock_timestamp(),700,'[]','fixture')`)
	var denied *pq.Error
	require.ErrorAs(t, err, &denied)
	require.Equal(t, pq.ErrorCode("42501"), denied.Code)
	_, err = conn.ExecContext(t.Context(), `INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields) VALUES(1,'staff_security','1','update','security_setup_mfa','1','2','[]')`)
	var permission *pq.Error
	require.ErrorAs(t, err, &permission)
	require.Equal(t, pq.ErrorCode("42501"), permission.Code)
}
