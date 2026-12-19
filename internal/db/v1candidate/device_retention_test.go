package v1candidate

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func deviceLimitFixture(t *testing.T) (queueFixture, *DeviceAdmissionStore, time.Time) {
	t.Helper()
	db, d, a, c, _, now := addonDraftFixture(t)
	ctx := context.Background()
	s, err := NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	f := queueFixture{a: a, c: c, now: now, ordinary: id(3110), bypass: id(3111), epoch: id(3112)}
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,FALSE,$2,1)`, f.epoch, *now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:retention:ordinary','current'),($3,$2,'bypass',1,'fixture:retention:bypass','current')`, f.ordinary, c.OwnerID, f.bypass)
	for i := 0; i < 4; i++ {
		_, err = s.Admit(ctx, deviceRequest(f, i, f.ordinary, currentDeviceRevision(t, f)))
		require.NoError(t, err)
	}
	view, err := s.List(ctx, c.OwnerID)
	require.NoError(t, err)
	require.Len(t, view.Devices, 4)
	// All share one controlled instant: UUID is the documented deterministic tie.
	ordered := append([]OwnerDevice(nil), view.Devices...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].RetentionRank < ordered[j].RetentionRank })
	for i, device := range ordered {
		require.Equal(t, view.Devices[i].ID, device.ID)
		require.Equal(t, *now, device.RegisteredAt)
		require.EqualValues(t, i, device.RetentionRank)
	}
	next := c
	next.ID = id(3120)
	next.Devices = 3
	_, err = d.CreateOrdinary(ctx, next)
	require.NoError(t, err)
	*now = now.Add(3 * time.Second)
	paidPeriodSource(t, db, d, next, *now, 3121)
	_, err = a.AllocatePaid(ctx, next.ID, c.OwnerID)
	require.NoError(t, err)
	terms, err := a.ReadTerms(ctx, c.OwnerID)
	require.NoError(t, err)
	return f, s, terms.Current.Period.End
}
func TestDeviceRetentionSQLSavedDefaultExactBoundaryAndReplay(t *testing.T) {
	f, s, boundary := deviceLimitFixture(t)
	ctx := context.Background()
	before, err := s.List(ctx, f.c.OwnerID)
	require.NoError(t, err)
	tx, e := f.a.db.BeginTx(ctx, nil)
	require.NoError(t, e)
	_, e = tx.ExecContext(ctx, `SET LOCAL TIME ZONE 'Asia/Kathmandu'`)
	require.NoError(t, e)
	shifted, e := deviceRegistry(ctx, tx, f.c.OwnerID)
	require.NoError(t, e)
	require.Equal(t, before.RegistryHash, shifted.Hash, "session timezone cannot change registry scope")
	require.NoError(t, tx.Rollback())
	ordered := append([]OwnerDevice(nil), before.Devices...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].RetentionRank < ordered[j].RetentionRank })
	want := []string{ordered[0].ID, ordered[1].ID, ordered[2].ID}
	sort.Strings(want)
	*f.now = boundary.Add(-time.Microsecond)
	r, err := s.ReconcileDeviceLimit(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.Empty(t, r.Revoked)
	*f.now = boundary
	r, err = s.ReconcileDeviceLimit(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, r.Explicit)
	require.Equal(t, want, r.Retained)
	require.Equal(t, []string{ordered[3].ID}, r.Revoked)
	_, err = s.ReconcileDeviceLimit(ctx, f.c.OwnerID)
	require.NoError(t, err)
	var n int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='device_cap_applied'`).Scan(&n))
	require.Equal(t, 1, n)
	reject(t, f.a.db, `UPDATE registered_devices SET registered_at=registered_at+interval '1 second',revision=revision+1`)
}
func TestDeviceRetentionSQLExplicitSelectionAndStaleSelectionCloses(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit", true: "stale"}[stale], func(t *testing.T) {
			f, s, boundary := deviceLimitFixture(t)
			ctx := context.Background()
			v, err := f.a.DeviceDecreaseView(ctx, f.c.OwnerID)
			require.NoError(t, err)
			c := deviceCommand(v)
			_, err = f.a.ScheduleDeviceDecrease(ctx, f.c.OwnerID, c)
			require.NoError(t, err)
			if stale {
				exec(t, f.a.db, `UPDATE registered_devices SET revision=revision+1 WHERE id=$1`, v.Devices[0].ID)
			}
			*f.now = boundary
			r, err := s.ReconcileDeviceLimit(ctx, f.c.OwnerID)
			if stale {
				require.ErrorIs(t, err, ErrDeviceRegistry)
				// Check the committed disabled target BEFORE any refreshing read.
				var target []byte
				require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&target))
				closed, e := decodeVPN(target)
				require.NoError(t, e)
				require.False(t, closed.Native.Enabled)
				view, e := s.List(ctx, f.c.OwnerID)
				require.NoError(t, e)
				for _, device := range view.Devices {
					require.Equal(t, "registered", device.State)
				}
				var raw []byte
				require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&raw))
				desired, e := decodeVPN(raw)
				require.NoError(t, e)
				require.False(t, desired.Native.Enabled)
				require.True(t, desired.AdmissionBlocked)
			} else {
				require.NoError(t, err)
				require.True(t, r.Explicit)
				want := append([]string(nil), c.KeepDevices...)
				sort.Strings(want)
				require.Equal(t, want, r.Retained)
			}
		})
	}
}
func TestDeviceRetentionSQLAtomicBoundaryRollback(t *testing.T) {
	f, s, boundary := deviceLimitFixture(t)
	*f.now = boundary
	exec(t, f.a.db, `CREATE FUNCTION device_retention_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-retention-failure'; END $$; CREATE TRIGGER device_retention_fixture_fault BEFORE INSERT ON admin_audit FOR EACH ROW WHEN (NEW.action='device_cap_applied') EXECUTE FUNCTION device_retention_fixture_fault()`)
	_, err := s.ReconcileDeviceLimit(context.Background(), f.c.OwnerID)
	require.Error(t, err)
	var revoked, receipts int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM registered_devices WHERE state='revoked'),(SELECT count(*) FROM admin_audit WHERE action='device_cap_applied')`).Scan(&revoked, &receipts))
	require.Zero(t, revoked)
	require.Zero(t, receipts)
	exec(t, f.a.db, `DROP TRIGGER device_retention_fixture_fault ON admin_audit`)
	r, err := s.ReconcileDeviceLimit(context.Background(), f.c.OwnerID)
	require.NoError(t, err)
	require.Len(t, r.Revoked, 1)
}
