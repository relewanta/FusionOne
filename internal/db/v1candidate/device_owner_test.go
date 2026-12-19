package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeviceOwnerSQLBypassOnlyViewOwnedUnbindAndReplay(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	d, err := s.Admit(ctx, deviceRequest(f, 1, f.bypass, 0))
	require.NoError(t, err)
	view, err := s.List(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.Len(t, view.Devices, 1)
	require.Equal(t, d.ID, view.Devices[0].ID)
	require.Equal(t, []string{"bypass"}, view.Devices[0].RegisteredVia)
	require.Len(t, view.Projections, 2)
	for _, p := range view.Projections {
		require.Equal(t, "pending", p.State)
	}
	wrong := DeviceUnbindCommand{ID: id(3000), OwnerID: userB, DeviceID: d.ID, ExpectedRevision: d.Revision}
	_, err = s.Unbind(ctx, wrong)
	require.ErrorIs(t, err, ErrDeviceRegistry)
	c := wrong
	c.OwnerID = f.c.OwnerID
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.Unbind(ctx, c); errs <- e }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var count int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='device_unbind'`).Scan(&count))
	require.Equal(t, 1, count)
	view, err = s.List(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "revoked", view.Devices[0].State)
	require.EqualValues(t, 2, view.RegistryRevision)
	_, err = s.Admit(ctx, deviceRequest(f, 1, f.ordinary, 2))
	require.ErrorIs(t, err, ErrDeviceRegistry)
	mutated := c
	mutated.ExpectedRevision++
	_, err = s.Unbind(ctx, mutated)
	require.ErrorIs(t, err, ErrDeviceRegistry)
}
func TestDeviceOwnerSQLSecondProjectionFailureSurvivesRestart(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	d, err := s.Admit(ctx, deviceRequest(f, 1, f.bypass, 0))
	require.NoError(t, err)
	_, err = s.Unbind(ctx, DeviceUnbindCommand{ID: id(3010), OwnerID: f.c.OwnerID, DeviceID: d.ID, ExpectedRevision: d.Revision})
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	f.driver.unknown = true
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.ErrorIs(t, err, ErrVPNUnknown)
	view, err := s.List(ctx, f.c.OwnerID)
	require.NoError(t, err)
	states := map[string]string{}
	for _, v := range view.Projections {
		states[v.Mode] = v.State
	}
	require.Equal(t, "applied", states["ordinary"])
	require.Equal(t, "pending_unresolved", states["bypass"])
	a, err := NewPeriodAllocator(ctx, f.a.db, func() time.Time { return *f.now }, nil, nil)
	require.NoError(t, err)
	resumed, err := NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	q, err := NewVPNQueue(ctx, a, f.q.policy, f.driver)
	require.NoError(t, err)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.unknown = false
	_, err = q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	view, err = resumed.List(ctx, f.c.OwnerID)
	require.NoError(t, err)
	for _, v := range view.Projections {
		require.Equal(t, "applied", v.State)
	}
	require.Equal(t, "revoked", view.Devices[0].State)
}
func TestDeviceOwnerSQLAtomicUnbindAndNilSessionAuthority(t *testing.T) {
	f, s := admissionFixture(t)
	ctx := context.Background()
	d, err := s.Admit(ctx, deviceRequest(f, 1, f.ordinary, 0))
	require.NoError(t, err)
	exec(t, f.a.db, `CREATE FUNCTION device_unbind_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-unbind-failure'; END $$; CREATE TRIGGER device_unbind_fixture_fault BEFORE UPDATE ON vpn_projection FOR EACH ROW EXECUTE FUNCTION device_unbind_fixture_fault()`)
	c := DeviceUnbindCommand{ID: id(3020), OwnerID: f.c.OwnerID, DeviceID: d.ID, ExpectedRevision: d.Revision}
	_, err = s.Unbind(ctx, c)
	require.Error(t, err)
	var state string
	var revision int64
	require.NoError(t, f.a.db.QueryRow(`SELECT state,revision FROM registered_devices WHERE id=$1`, d.ID).Scan(&state, &revision))
	require.Equal(t, "registered", state)
	require.Equal(t, d.Revision, revision)
	var receipts int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE id=$1`, c.ID).Scan(&receipts))
	require.Zero(t, receipts)
	exec(t, f.a.db, `DROP TRIGGER device_unbind_fixture_fault ON vpn_projection`)
	s.authority = nil
	_, err = s.Unbind(ctx, c)
	require.ErrorIs(t, err, ErrDeviceAdmission)
	_, err = s.List(ctx, c.OwnerID)
	require.ErrorIs(t, err, ErrDeviceAdmission)
}
