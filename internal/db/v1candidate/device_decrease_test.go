package v1candidate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/testutil"
)

func deviceCommand(v DeviceDecreaseView) DeviceDecreaseCommand {
	return DeviceDecreaseCommand{CommandID: uuid.NewString(), PeriodID: v.PeriodID, PeriodRevision: v.PeriodRevision, AnchorVersion: v.AnchorVersion, TargetLimit: 3, KeepDevices: []string{v.Devices[1].ID, v.Devices[2].ID, v.Devices[3].ID}, RegistryHash: v.RegistryHash}
}
func TestDeviceDecreaseSQLSelectionReplayAndBoundary(t *testing.T) {
	f := testutil.R1PaidDevices(t, InstallFresh)
	ctx := context.Background()
	a, err := NewPeriodAllocator(ctx, f.DB, func() time.Time { return *f.Now }, nil, nil)
	require.NoError(t, err)
	v, err := a.DeviceDecreaseView(ctx, f.Owner)
	require.NoError(t, err)
	c := deviceCommand(v)
	plan, err := a.ScheduleDeviceDecrease(ctx, f.Owner, c)
	require.NoError(t, err)
	require.Equal(t, f.Now.Add(24*time.Hour), plan.AppliesAt)
	require.EqualValues(t, 1, plan.Revision)
	before, err := a.ReadTerms(ctx, f.Owner)
	require.NoError(t, err)
	require.EqualValues(t, 10, before.Devices, "intent cannot reduce paid cap")
	replay, err := a.ScheduleDeviceDecrease(ctx, f.Owner, c)
	require.NoError(t, err)
	require.Equal(t, plan, replay)
	var devices, cash int
	require.NoError(t, f.DB.QueryRow(`SELECT (SELECT count(*) FROM registered_devices WHERE state='registered'),(SELECT count(*) FROM financial_events)`).Scan(&devices, &cash))
	require.Equal(t, 4, devices)
	require.Equal(t, 1, cash)
	_, err = a.ScheduleDeviceDecrease(ctx, f.OtherOwner, c)
	require.Error(t, err)
	*f.Now = plan.AppliesAt
	view, err := a.ReadTerms(ctx, f.Owner)
	require.NoError(t, err)
	require.Zero(t, view.Devices, "expired source does not gain a new period from preference")
	replay, err = a.ScheduleDeviceDecrease(ctx, f.Owner, c)
	require.NoError(t, err)
	require.Equal(t, plan, replay)
	reject(t, f.DB, `DELETE FROM device_change_plans WHERE user_id=$1`, f.Owner)
}
func TestDeviceDecreaseSQLConcurrentCASAndRegistryFence(t *testing.T) {
	f := testutil.R1PaidDevices(t, InstallFresh)
	ctx := context.Background()
	a, err := NewPeriodAllocator(ctx, f.DB, func() time.Time { return *f.Now }, nil, nil)
	require.NoError(t, err)
	v, err := a.DeviceDecreaseView(ctx, f.Owner)
	require.NoError(t, err)
	first := deviceCommand(v)
	second := first
	second.CommandID = uuid.NewString()
	var wg sync.WaitGroup
	out := make(chan error, 2)
	start := make(chan struct{})
	for _, c := range []DeviceDecreaseCommand{first, second} {
		wg.Add(1)
		go func(c DeviceDecreaseCommand) {
			defer wg.Done()
			<-start
			_, err := a.ScheduleDeviceDecrease(ctx, f.Owner, c)
			out <- err
		}(c)
	}
	close(start)
	wg.Wait()
	close(out)
	ok, conflict := 0, 0
	for err := range out {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
			conflict++
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, conflict)
	current, err := a.DeviceDecreaseView(ctx, f.Owner)
	require.NoError(t, err)
	next := deviceCommand(current)
	next.ExpectedRevision = current.Plan.Revision
	exec(t, f.DB, `UPDATE registered_devices SET revision=revision+1 WHERE id=$1`, f.Devices[0])
	_, err = a.ScheduleDeviceDecrease(ctx, f.Owner, next)
	require.ErrorIs(t, err, orderdraft.ErrSelectionChanged)
}
func TestDeviceDecreaseSQLAuditRollbackAndExplicitOwnership(t *testing.T) {
	f := testutil.R1PaidDevices(t, InstallFresh)
	ctx := context.Background()
	a, err := NewPeriodAllocator(ctx, f.DB, func() time.Time { return *f.Now }, nil, nil)
	require.NoError(t, err)
	v, err := a.DeviceDecreaseView(ctx, f.Owner)
	require.NoError(t, err)
	c := deviceCommand(v)
	foreign := c
	foreign.KeepDevices = append([]string(nil), c.KeepDevices...)
	foreign.KeepDevices[0] = uuid.NewString()
	_, err = a.ScheduleDeviceDecrease(ctx, f.Owner, foreign)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
	exec(t, f.DB, `CREATE FUNCTION fixture_plan_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_plan_fault BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fixture_plan_fault()`)
	_, err = a.ScheduleDeviceDecrease(ctx, f.Owner, c)
	require.Error(t, err)
	var count int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM device_change_plans`).Scan(&count))
	require.Zero(t, count)
	exec(t, f.DB, `DROP TRIGGER fixture_plan_fault ON admin_audit`)
	_, err = a.ScheduleDeviceDecrease(ctx, f.Owner, c)
	require.NoError(t, err)
}
