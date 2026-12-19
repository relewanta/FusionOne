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

func TestSnapshotRestoreSQLFreshEpochCASPausedSalesAndRollback(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	sales, _, _ := fixtureSales(t, db, now)
	seedOpenSalesFixture(t, db)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state WHERE singleton`).Scan(&rev))
	hash := strings.Repeat("a", 64)
	for _, c := range []struct {
		epoch    string
		revision int64
		hash     string
	}{{uuid.NewString(), rev, hash}, {epoch, rev + 1, hash}, {epoch, rev, "not-a-hash"}} {
		require.Error(t, sales.CompleteSnapshotRestore(t.Context(), c.epoch, c.revision, c.hash))
	}
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	// Failure of completion audit must roll the entire hold transition back.
	exec(t, db, `CREATE FUNCTION snapshot_audit_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='snapshot_restore_completed' THEN RAISE EXCEPTION 'fixture audit failure'; END IF; RETURN NEW; END $$`)
	exec(t, db, `CREATE TRIGGER snapshot_audit_fail BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION snapshot_audit_fail()`)
	require.Error(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, hash))
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	exec(t, db, `DROP TRIGGER snapshot_audit_fail ON admin_audit`)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- sales.CompleteSnapshotRestore(t.Context(), epoch, rev, hash) }()
	}
	wg.Wait()
	close(results)
	successes := 0
	for e := range results {
		if e == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	skew := time.Second
	reader, err := NewRestoreSessionReader(db, &skew)
	require.NoError(t, err)
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.NoError(t, p.Available(*now))
	var open int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode<>'paused'`).Scan(&open))
	require.Zero(t, open)
	// Ordinary process restart is a read, not a new epoch/automatic completion.
	next, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Equal(t, epoch, next.Epoch)
	// A later ordinary emergency is not a fresh restore, even with the exact
	// current revision and the old epoch's valid BeginRestore audit.
	require.NoError(t, reader.EmergencySecurity(t.Context(), recovery.SecurityIntent{OperationID: uuid.NewString()}, "uncertain_local_commit"))
	require.NoError(t, db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.ErrorIs(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, hash), auth.ErrRestoreSession)
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	second, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, epoch, second)
	require.ErrorIs(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, hash), auth.ErrRestoreSession)
}

func TestSnapshotRestoreSQLCannotClearUnknownNativeWrite(t *testing.T) {
	f := newQueueFixture(t, true)
	scope, err := f.q.Claim(t.Context(), f.ordinary)
	require.NoError(t, err)
	require.NoError(t, f.q.Unknown(t.Context(), scope))
	sales, err := NewSalesStore(f.a.db, func() time.Time { return *f.now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(t.Context())
	require.NoError(t, err)
	var rev int64
	require.NoError(t, f.a.db.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&rev))
	require.ErrorIs(t, sales.CompleteSnapshotRestore(t.Context(), epoch, rev, strings.Repeat("a", 64)), auth.ErrRestoreSession)
	var held bool
	require.NoError(t, f.a.db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	var phase string
	require.NoError(t, f.a.db.QueryRow(`SELECT phase FROM vpn_write_attempts WHERE id=$1`, scope.AttemptID).Scan(&phase))
	require.Equal(t, "unknown", phase)
}
