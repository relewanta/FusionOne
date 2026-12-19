package v1candidate

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
)

func TestSupportUpgradeSQLHeldSourceReplayPreservesExistingMessageAndACL(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, staffSecuritySQL)
	old := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL))
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(old[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,3)`, id(91001))
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, id(91002))
	exec(t, db, `INSERT INTO support_tickets(id,user_id,revision,state) VALUES($1,$2,1,'open')`, id(91003), id(91002))
	exec(t, db, `INSERT INTO support_messages(id,ticket_id,user_id,body) VALUES($1,$2,$3,'existing help')`, id(91004), id(91003), id(91002))
	exec(t, db, `CREATE ROLE support_upgrade_reader NOLOGIN; CREATE ROLE support_upgrade_writer NOLOGIN; GRANT SELECT ON support_messages TO support_upgrade_reader; GRANT SELECT,INSERT,UPDATE ON support_messages TO support_upgrade_writer`)
	t.Cleanup(func() {
		exec(t, db, `DROP OWNED BY support_upgrade_reader,support_upgrade_writer; DROP ROLE support_upgrade_reader,support_upgrade_writer`)
	})
	// Existing ACL changes are legitimate pre-upgrade catalog inputs.
	catalog, err = catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET catalog_hash=$1`, catalog)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- UpgradeSupportTEST(t.Context(), db) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var held bool
	var rev int
	var text string
	var number int64
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,revision FROM security_recovery_state`).Scan(&held, &rev))
	require.True(t, held)
	require.Equal(t, 3, rev)
	require.NoError(t, db.QueryRow(`SELECT body,message_number FROM support_messages WHERE id=$1`, id(91004)).Scan(&text, &number))
	require.Equal(t, "existing help", text)
	require.Positive(t, number)
	var canRead, canWrite, canUse, public bool
	require.NoError(t, db.QueryRow(`SELECT has_table_privilege('support_upgrade_reader','support_ingress_usage','SELECT'),has_table_privilege('support_upgrade_reader','support_ingress_usage','INSERT'),has_sequence_privilege('support_upgrade_writer','support_messages_message_number_seq','USAGE'),EXISTS(SELECT 1 FROM pg_class c,LATERAL aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) a WHERE c.oid='support_ingress_usage'::regclass AND a.grantee=0)`).Scan(&canRead, &canWrite, &canUse, &public))
	require.True(t, canRead)
	require.False(t, canWrite)
	require.True(t, canUse)
	require.False(t, public)
}

func TestSupportUpgradeSQLPreviousTextCatalogPreservesCursorsAndHold(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, staffSecuritySQL)
	exec(t, db, supportSQL)
	previous := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL))
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(previous[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,9)`, id(91011))
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, id(91012))
	exec(t, db, `INSERT INTO support_tickets(id,user_id,revision,state) VALUES($1,$2,4,'open')`, id(91013), id(91012))
	exec(t, db, `INSERT INTO support_messages(id,ticket_id,user_id,body,message_number) VALUES($1,$2,$3,'preserved',7)`, id(91014), id(91013), id(91012))
	exec(t, db, `INSERT INTO support_read_cursors VALUES($1,'admin:1',7)`, id(91013))
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var held bool
	var revision, cursor, assignment int
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,revision FROM security_recovery_state`).Scan(&held, &revision))
	require.True(t, held)
	require.Equal(t, 9, revision)
	require.NoError(t, db.QueryRow(`SELECT message_id FROM support_read_cursors WHERE ticket_id=$1`, id(91013)).Scan(&cursor))
	require.Equal(t, 7, cursor)
	require.NoError(t, db.QueryRow(`SELECT revision,COALESCE(assigned_admin_id,0) FROM support_tickets WHERE id=$1`, id(91013)).Scan(&revision, &assignment))
	require.Equal(t, 4, revision)
	require.Zero(t, assignment)
}

func TestSupportUpgradeSQLPreviousTextRequiresHoldAndExactCatalog(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, staffSecuritySQL)
	exec(t, db, supportSQL)
	previous := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL))
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(previous[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,false,NOW(),1)`, id(91021))
	require.ErrorContains(t, UpgradeSupportTEST(t.Context(), db), "held_test_primary_required")
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true,restore_completed_at=NULL`)
	exec(t, db, `ALTER TABLE support_tickets ADD COLUMN unapproved text`)
	require.ErrorContains(t, UpgradeSupportTEST(t.Context(), db), "schema_catalog_drift")
	var applied bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='support_tickets' AND column_name='assigned_admin_id')`).Scan(&applied))
	require.False(t, applied)
}

func TestSupportUpgradeSQLPreviousTeamCatalogPreservesAssignmentAndTemplateACL(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, staffSecuritySQL)
	exec(t, db, supportSQL)
	exec(t, db, supportTeamSQL)
	previous := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL))
	exec(t, db, `CREATE ROLE template_upgrade_reader NOLOGIN;CREATE ROLE template_upgrade_writer NOLOGIN; GRANT SELECT ON support_messages TO template_upgrade_reader; GRANT SELECT,INSERT,UPDATE ON support_messages TO template_upgrade_writer`)
	t.Cleanup(func() {
		exec(t, db, `DROP OWNED BY template_upgrade_reader,template_upgrade_writer;DROP ROLE template_upgrade_reader,template_upgrade_writer`)
	})
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(previous[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,12)`, id(91031))
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, id(91032))
	var staff int
	require.NoError(t, db.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('assigned','synthetic','moderator') RETURNING id`).Scan(&staff))
	exec(t, db, `INSERT INTO support_tickets(id,user_id,revision,state,assigned_admin_id) VALUES($1,$2,5,'open',$3)`, id(91033), id(91032), staff)
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var assigned, revision int
	var held bool
	require.NoError(t, db.QueryRow(`SELECT assigned_admin_id,revision FROM support_tickets WHERE id=$1`, id(91033)).Scan(&assigned, &revision))
	require.Equal(t, staff, assigned)
	require.Equal(t, 5, revision)
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,revision FROM security_recovery_state`).Scan(&held, &revision))
	require.True(t, held)
	require.Equal(t, 12, revision)
	var read, write, selectSeq, updateSeq bool
	require.NoError(t, db.QueryRow(`SELECT has_table_privilege('template_upgrade_reader','support_templates','SELECT'),has_table_privilege('template_upgrade_reader','support_templates','INSERT'),has_sequence_privilege('template_upgrade_reader','support_template_revision_seq','SELECT'),has_sequence_privilege('template_upgrade_reader','support_template_revision_seq','UPDATE')`).Scan(&read, &write, &selectSeq, &updateSeq))
	require.True(t, read)
	require.False(t, write)
	require.True(t, selectSeq)
	require.False(t, updateSeq)
	require.NoError(t, db.QueryRow(`SELECT has_table_privilege('template_upgrade_writer','support_templates','DELETE'),has_sequence_privilege('template_upgrade_writer','support_template_revision_seq','USAGE')`).Scan(&write, &selectSeq))
	require.True(t, write)
	require.True(t, selectSeq)
}

func TestSupportUpgradeSQLPreviousTemplatesPreservesRevisionsAndFileACL(t *testing.T) {
	db := staffUpgradeDB(t, true)
	exec(t, db, staffSecuritySQL)
	exec(t, db, supportSQL)
	exec(t, db, supportTeamSQL)
	exec(t, db, supportTemplatesSQL)
	old := sha256.Sum256([]byte(schemaSQL + staffSecuritySQL + supportSQL + supportTeamSQL + supportTemplatesSQL))
	exec(t, db, `CREATE ROLE file_upgrade_reader NOLOGIN;CREATE ROLE file_upgrade_writer NOLOGIN;GRANT SELECT ON support_messages TO file_upgrade_reader;GRANT SELECT,INSERT,UPDATE ON support_messages TO file_upgrade_writer`)
	t.Cleanup(func() {
		exec(t, db, `DROP OWNED BY file_upgrade_reader,file_upgrade_writer;DROP ROLE file_upgrade_reader,file_upgrade_writer`)
	})
	catalog, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, hex.EncodeToString(old[:]), catalog)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,11)`, id(91031))
	exec(t, db, `INSERT INTO support_templates(id,title,text) VALUES(12,'existing','retained')`)
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM support_templates WHERE id=12`).Scan(&revision))
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, UpgradeSupportTEST(t.Context(), db))
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var after, root int64
	require.NoError(t, db.QueryRow(`SELECT owner_revision FROM support_templates WHERE id=12`).Scan(&after))
	require.Equal(t, revision, after)
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state WHERE recovery_hold AND restore_completed_at IS NULL`).Scan(&root))
	require.Equal(t, int64(11), root)
	var read, write, writer bool
	require.NoError(t, db.QueryRow(`SELECT has_table_privilege('file_upgrade_reader','support_file_requests','SELECT'),has_table_privilege('file_upgrade_reader','support_file_requests','INSERT'),has_table_privilege('file_upgrade_writer','support_file_requests','INSERT')`).Scan(&read, &write, &writer))
	require.True(t, read)
	require.False(t, write)
	require.True(t, writer)
}
