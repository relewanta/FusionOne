package v1candidate

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGuideMediaUpgradePromotesExactHeldSchemaIdempotently(t *testing.T) {
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("owned SQL fixture required")
	}
	require.Equal(t, catalogDSN, dsn)
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	name := "fusion_r1_test_guide_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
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
	require.NoError(t, InstallFresh(t.Context(), db))

	// Reconstruct the exact accepted pre-guide-media layout using the fresh
	// schema as a fixture, then bind its real catalog hash to the old source.
	for _, statement := range []string{
		`DROP TRIGGER guide_image_owner_revision_stamp ON guide_images`,
		`DROP TABLE guide_images`, `DROP TABLE settings`,
		`DROP FUNCTION advance_guide_image_owner_revision()`,
		`DROP SEQUENCE guide_image_owner_revision_seq`,
		`ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_operation_id_key`,
		`ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_resource_check`,
		`ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_subject_id_check`,
		`ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_action_check`,
		`ALTER TABLE owner_domain_audit DROP CONSTRAINT owner_domain_audit_reason_code_check`,
		`ALTER TABLE owner_domain_audit DROP COLUMN operation_id`,
		`ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_resource_check CHECK(resource='staff_security')`,
		`ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_subject_id_check CHECK(subject_id ~ '^[1-9][0-9]{0,18}$')`,
		`ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_action_check CHECK(action='update')`,
		`ALTER TABLE owner_domain_audit ADD CONSTRAINT owner_domain_audit_reason_code_check CHECK(reason_code IN ('security_setup_mfa','security_enable_mfa','security_disable_mfa','security_password','security_revoke_all'))`,
	} {
		_, err = db.ExecContext(t.Context(), statement)
		require.NoError(t, err, statement)
	}
	baselineCatalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preGuideMediaFingerprint(), baselineCatalog)
	require.NoError(t, err)
	epoch := uuid.New()
	_, err = db.ExecContext(t.Context(), `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,7)`, epoch)
	require.NoError(t, err)
	var adminID int
	err = db.QueryRowContext(t.Context(), `INSERT INTO admin_users(login,password_hash,role) VALUES('guide-owner','fixture','admin') RETURNING id`).Scan(&adminID)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields) VALUES($1,'staff_security',CAST($2 AS text),'update','security_password','1','2','["password"]')`, adminID, adminID)
	require.NoError(t, err)
	var originalID int64
	var originalAudit string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT id FROM owner_domain_audit`).Scan(&originalID))
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT id||':'||actor_id||':'||resource||':'||subject_id||':'||action||':'||reason_code||':'||before_revision||':'||after_revision||':'||changed_fields::text FROM owner_domain_audit WHERE id=$1`, originalID).Scan(&originalAudit))
	var originalUserCount int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM admin_users`).Scan(&originalUserCount))
	runtimeRole := "fusion_runtime_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
	_, err = admin.ExecContext(t.Context(), `CREATE ROLE "`+runtimeRole+`" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS`)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.ExecContext(context.Background(), `DROP ROLE IF EXISTS "`+runtimeRole+`"`) })

	_, err = db.ExecContext(t.Context(), `UPDATE security_recovery_state SET recovery_hold=false WHERE singleton`)
	require.NoError(t, err)
	require.Error(t, UpgradeGuideMedia(t.Context(), db, runtimeRole), "an unheld database must not be upgraded")
	_, err = db.ExecContext(t.Context(), `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- UpgradeGuideMedia(context.Background(), db, runtimeRole) }()
	}
	wg.Wait()
	close(errs)
	for upgradeErr := range errs {
		require.NoError(t, upgradeErr)
	}
	require.NoError(t, UpgradeGuideMedia(t.Context(), db, runtimeRole))
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var held bool
	var revision int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT recovery_hold,revision FROM security_recovery_state WHERE singleton`).Scan(&held, &revision))
	require.True(t, held)
	require.Equal(t, 7, revision)
	var auditCount int64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM owner_domain_audit WHERE id=$1`, originalID).Scan(&auditCount))
	require.EqualValues(t, 1, auditCount)
	var auditAfter string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT id||':'||actor_id||':'||resource||':'||subject_id||':'||action||':'||reason_code||':'||before_revision||':'||after_revision||':'||changed_fields::text FROM owner_domain_audit WHERE id=$1`, originalID).Scan(&auditAfter))
	require.Equal(t, originalAudit, auditAfter)
	var userCount int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM admin_users`).Scan(&userCount))
	require.Equal(t, originalUserCount, userCount)
	var media, settings int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM guide_images),(SELECT count(*) FROM settings)`).Scan(&media, &settings))
	require.Zero(t, media)
	require.Equal(t, 2, settings)
	postCatalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	storedSource, storedCatalog := "", ""
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton`).Scan(&storedSource, &storedCatalog))
	require.Equal(t, Fingerprint(), storedSource)
	require.Equal(t, postCatalog, storedCatalog)
	var settingsRead, imageWrite, auditRead bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT has_table_privilege($1,'settings','SELECT'),has_table_privilege($1,'guide_images','INSERT'),has_table_privilege($1,'owner_domain_audit','SELECT')`, runtimeRole).Scan(&settingsRead, &imageWrite, &auditRead))
	require.True(t, settingsRead && imageWrite && auditRead)

}
