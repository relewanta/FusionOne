package v1candidate

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/recovery"
)

func TestMaintenanceHoldReleaseSQL(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	sales, _, _ := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, strings.Repeat("a", 64)))
	var audit string
	require.NoError(t, db.QueryRow(`SELECT id::text FROM admin_audit WHERE action='snapshot_restore_completed'`).Scan(&audit))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	*now = now.Add(time.Minute)
	for _, c := range []struct {
		epoch, audit, evidence string
		rev                    int64
	}{
		{uuid.NewString(), audit, "maintenance_ref", rev}, {epoch, uuid.NewString(), "maintenance_ref", rev},
		{epoch, audit, "maintenance_ref", rev + 1}, {epoch, audit, "", rev},
	} {
		require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), c.epoch, c.rev, c.audit, c.evidence), auth.ErrRestoreSession)
	}
	exec(t, db, `INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) VALUES($1,'user','fixture',1,'ban',$2,$3,'pending')`, uuid.NewString(), strings.Repeat("a", 64), epoch)
	require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"), auth.ErrRestoreSession)
	exec(t, db, `DELETE FROM security_restrictions`)
	exec(t, db, `UPDATE sales_policy SET reason='other_hold',revision=revision+1 WHERE scope='all'`)
	require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"), auth.ErrRestoreSession)
	exec(t, db, `UPDATE sales_policy SET reason='snapshot_restore_sales_paused',revision=revision+1 WHERE scope='all'`)
	exec(t, db, `CREATE FUNCTION reject_maintenance_release() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='maintenance_hold_released' THEN RAISE EXCEPTION 'fixture'; END IF; RETURN NEW; END $$`)
	exec(t, db, `CREATE TRIGGER reject_maintenance_release BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION reject_maintenance_release()`)
	require.Error(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"))
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	exec(t, db, `DROP TRIGGER reject_maintenance_release ON admin_audit`)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref")
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		}
	}
	require.Equal(t, 1, success)
	var cutoff time.Time
	var paused int
	require.NoError(t, db.QueryRow(`SELECT recovery_hold,restore_completed_at FROM security_recovery_state`).Scan(&held, &cutoff))
	require.False(t, held)
	require.Equal(t, now.UTC(), cutoff.UTC())
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='paused'`).Scan(&paused))
	require.Equal(t, 4, paused)
}

func TestMaintenanceHoldReleaseRejectsEmergencyAudit(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	*now = time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Microsecond)
	sales, _, _ := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, strings.Repeat("a", 64)))
	var audit string
	var completed time.Time
	require.NoError(t, db.QueryRow(`SELECT id::text,occurred_at FROM admin_audit WHERE action='snapshot_restore_completed'`).Scan(&audit, &completed))
	*now = now.Add(time.Minute)
	skew := time.Second
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	require.NoError(t, reader.EmergencySecurity(t.Context(), recovery.SecurityIntent{OperationID: uuid.NewString()}, "uncertain_local_commit"))
	// Even forged legacy-looking policy/cutoff cannot erase an emergency audit.
	exec(t, db, `UPDATE sales_policy SET mode='paused',reason='snapshot_restore_sales_paused',revision=revision+1`)
	exec(t, db, `UPDATE security_recovery_state SET restore_completed_at=$1`, completed)
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"), auth.ErrRestoreSession)
}

func TestMaintenanceHoldReleaseRejectsUnknownNativeAttempt(t *testing.T) {
	f := newQueueFixture(t, true)
	sales, err := NewSalesStore(f.a.db, func() time.Time { return *f.now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, strings.Repeat("a", 64)))
	var audit string
	require.NoError(t, f.a.db.QueryRow(`SELECT id::text FROM admin_audit WHERE action='snapshot_restore_completed'`).Scan(&audit))
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.NoError(t, f.q.Unknown(t.Context(), scope))
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	*f.now = f.now.Add(time.Minute)
	require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"), auth.ErrRestoreSession)
}

func TestMaintenanceHoldReleaseRejectsUnresolvedPayment(t *testing.T) {
	db, _, journal, command, _, _, now := checkoutFixture(t, false)
	_, err := journal.Claim(t.Context(), command)
	require.NoError(t, err)
	sales, err := NewSalesStore(db, func() time.Time { return *now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, strings.Repeat("a", 64)))
	var audit string
	require.NoError(t, db.QueryRow(`SELECT id::text FROM admin_audit WHERE action='snapshot_restore_completed'`).Scan(&audit))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	*now = now.Add(time.Minute)
	require.ErrorIs(t, sales.ReleaseMaintenanceHold(t.Context(), epoch, rev, audit, "maintenance_ref"), auth.ErrRestoreSession)
}
