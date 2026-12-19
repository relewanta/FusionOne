package v1candidate

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
)

func transitionFixture(t *testing.T, a *PeriodAllocator, now *time.Time) *TransitionProcessor {
	t.Helper()
	p, err := NewTransitionProcessor(a)
	require.NoError(t, err)
	// Controlled trusted test clock, never a production/native time proof.
	p.clock = func(context.Context, *sql.Tx) (time.Time, error) { return *now, nil }
	return p
}
func syntheticPriorDelivery(t *testing.T, a *PeriodAllocator) {
	t.Helper()
	exec(t, a.db, `UPDATE vpn_projection SET applied_generation=desired_generation,phase='terminal',last_safe_error=NULL`)
	// Only a synthetic prior marker for lag accounting; no Native proof asserted.
}
func transitionDraftStore(t *testing.T, f queueFixture) *DraftStore {
	t.Helper()
	d, err := NewDraftStore(context.Background(), f.a.db, DraftPolicy{TTL: time.Minute, DataPolicyRef: "fixture-transition-only", Limits: orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "synthetic-device-capability", PSPEvidenceRef: "synthetic-merchant-capability"}}, func() time.Time { return *f.now })
	require.NoError(t, err)
	return d
}
func TestTransitionSQLSeveralMissedBoundariesOriginalLagAndRestart(t *testing.T) {
	f, _, firstBoundary := deviceLimitFixture(t)
	ctx := context.Background()
	syntheticPriorDelivery(t, f.a)
	var lastEnd time.Time
	var before int
	require.NoError(t, f.a.db.QueryRow(`SELECT MAX(ends_at),count(*) FROM access_periods WHERE user_id=$1`, f.c.OwnerID).Scan(&lastEnd, &before))
	p := transitionFixture(t, f.a, f.now)
	*f.now = lastEnd.Add(time.Hour)
	rows, err := p.ScanDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, firstBoundary, rows[0].OriginalDueAt)
	require.Equal(t, *f.now, rows[0].ComputedAt)
	var due sql.NullTime
	var devices int
	var generation int64
	require.NoError(t, f.a.db.QueryRow(`SELECT next_transition_at,devices,generation FROM account_entitlement_projection WHERE user_id=$1`, f.c.OwnerID).Scan(&due, &devices, &generation))
	require.False(t, due.Valid)
	require.Zero(t, devices)
	var oldest time.Time
	var enabled int
	require.NoError(t, f.a.db.QueryRow(`SELECT MIN(oldest_due_at),count(*) FILTER(WHERE desired->'native'->>'enabled'='true') FROM vpn_projection`).Scan(&oldest, &enabled))
	require.Equal(t, firstBoundary, oldest)
	require.Zero(t, enabled)
	a, err := NewPeriodAllocator(ctx, f.a.db, func() time.Time { return *f.now }, nil, nil)
	require.NoError(t, err)
	resumed := transitionFixture(t, a, f.now)
	more, remaining, err := resumed.CatchUp(ctx, 10, 2)
	require.NoError(t, err)
	require.Empty(t, more)
	require.False(t, remaining)
	var after int
	var replayGen int64
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE user_id=$1),generation FROM account_entitlement_projection WHERE user_id=$1`, f.c.OwnerID).Scan(&after, &replayGen))
	require.Equal(t, before, after)
	require.Equal(t, generation, replayGen)
}
func TestTransitionSQLBoundedParallelScansCatchUpWithoutRedis(t *testing.T) {
	f, _, _ := deviceLimitFixture(t)
	ctx := context.Background()
	v, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	policy := v.Current.Policy.Snapshot()
	for n := 0; n < 6; n++ {
		owner := id(4000 + n)
		exec(t, f.a.db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, owner)
		exec(t, f.a.db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,$3,'current'),($4,$2,'bypass',1,$5,'current')`, id(4020+n*2), owner, fmt.Sprintf("fixture:transition:%d:ordinary", n), id(4021+n*2), fmt.Sprintf("fixture:transition:%d:bypass", n))
		_, err = f.a.GrantNonpaid(ctx, owner, entitlement.Source{Kind: "operator", Ref: fmt.Sprintf("fixture-transition-%d", n), Actor: "fixture", Reason: "fixture-only"}, policy, 1)
		require.NoError(t, err)
	}
	var countBefore int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&countBefore))
	p := transitionFixture(t, f.a, f.now)
	*f.now = f.now.Add(24*time.Hour + time.Second)
	first, err := p.ScanDue(ctx, 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	var wg sync.WaitGroup
	results := make(chan []TransitionResult, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); rows, e := p.ScanDue(ctx, 2); results <- rows; errs <- e }()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	seen := map[string]bool{first[0].OwnerID: true}
	for rows := range results {
		for _, row := range rows {
			require.False(t, seen[row.OwnerID])
			seen[row.OwnerID] = true
		}
	}
	rest, remaining, err := p.CatchUp(ctx, 1, 3)
	require.NoError(t, err)
	require.False(t, remaining)
	for _, row := range rest {
		require.False(t, seen[row.OwnerID])
		seen[row.OwnerID] = true
	}
	require.Len(t, seen, 7)
	require.True(t, seen[f.c.OwnerID])
	var countAfter int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&countAfter))
	require.Equal(t, countBefore, countAfter)
}
func TestTransitionSQLConcurrentLatePaymentAndRetainedDevices(t *testing.T) {
	f, _, boundaryAt := deviceLimitFixture(t)
	ctx := context.Background()
	d := transitionDraftStore(t, f)
	*f.now = boundaryAt.Add(-3 * time.Second)
	late := f.c
	late.ID = id(4100)
	late.Devices = 3
	_, err := d.CreateOrdinary(ctx, late)
	require.NoError(t, err)
	*f.now = boundaryAt.Add(2 * time.Second)
	paidPeriodSource(t, f.a.db, d, late, *f.now, 4101)
	syntheticPriorDelivery(t, f.a)
	p := transitionFixture(t, f.a, f.now)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); _, e := p.ScanDue(ctx, 10); errs <- e }()
	go func() { defer wg.Done(); _, e := f.a.AllocatePaid(ctx, late.ID, f.c.OwnerID); errs <- e }()
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	v, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 3, v.Devices)
	require.NotNil(t, v.Next)
	require.Equal(t, v.Current.Period.End, v.Next.Period.Start)
	var periods, registered, revoked int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE user_id=$1),(SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'),(SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='revoked')`, f.c.OwnerID).Scan(&periods, &registered, &revoked))
	require.Equal(t, 3, periods)
	require.Equal(t, 3, registered)
	require.Equal(t, 1, revoked)
	var oldest time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT MIN(oldest_due_at) FROM vpn_projection`).Scan(&oldest))
	require.Equal(t, boundaryAt, oldest)
	_, err = f.a.AllocatePaid(ctx, late.ID, f.c.OwnerID)
	require.NoError(t, err)
	rows, err := p.ScanDue(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, rows)
}
func TestTransitionSQLDueEnqueueFailureRollsBackSourceAndSelection(t *testing.T) {
	f, _, boundaryAt := deviceLimitFixture(t)
	ctx := context.Background()
	p := transitionFixture(t, f.a, f.now)
	syntheticPriorDelivery(t, f.a)
	var generation int64
	require.NoError(t, f.a.db.QueryRow(`SELECT generation FROM account_entitlement_projection WHERE user_id=$1`, f.c.OwnerID).Scan(&generation))
	*f.now = boundaryAt
	exec(t, f.a.db, `CREATE FUNCTION transition_fixture_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic-transition-failure'; END $$; CREATE TRIGGER transition_fixture_fault BEFORE UPDATE ON vpn_projection FOR EACH ROW EXECUTE FUNCTION transition_fixture_fault()`)
	_, err := p.ScanDue(ctx, 1)
	require.Error(t, err)
	var savedGeneration int64
	var due time.Time
	var revoked int
	require.NoError(t, f.a.db.QueryRow(`SELECT generation,next_transition_at,(SELECT count(*) FROM registered_devices WHERE state='revoked') FROM account_entitlement_projection WHERE user_id=$1`, f.c.OwnerID).Scan(&savedGeneration, &due, &revoked))
	require.Equal(t, generation, savedGeneration)
	require.Equal(t, boundaryAt, due)
	require.Zero(t, revoked)
	exec(t, f.a.db, `DROP TRIGGER transition_fixture_fault ON vpn_projection`)
	rows, err := p.ScanDue(ctx, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE state='revoked'`).Scan(&revoked))
	require.Equal(t, 1, revoked)
}
func TestTransitionSQLNativeExpiryBoundedByCurrentAddonAndPeriod(t *testing.T) {
	f, s, boundaryAt := deviceLimitFixture(t)
	ctx := context.Background()
	d := transitionDraftStore(t, f)
	v, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	c := AddonDraftCommand{ID: id(4200), OwnerID: f.c.OwnerID, PeriodID: v.Current.ID, Channel: "web", Quantity: 1, ExpectedPeriodRevision: v.Current.PeriodRevision, ExpectedAnchorVersion: v.Current.AnchorVersion, ExpectedBaseLimit: v.Devices}
	draft, err := d.CreateAddon(ctx, c)
	require.NoError(t, err)
	recordAddonPaidFixture(t, f.a.db, draft, f.now.Add(time.Microsecond), 4201)
	*f.now = f.now.Add(time.Millisecond)
	_, err = f.a.ApplyAddon(ctx, draft.ID, f.c.OwnerID)
	require.NoError(t, err)
	v, err = f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	proof := boundary(*v.Current, *f.now)
	proof.Devices = v.Devices
	_, err = f.a.ConfirmActivation(ctx, proof)
	require.NoError(t, err)
	_, err = s.Admit(ctx, deviceRequest(f, 100, f.bypass, currentDeviceRevision(t, f)))
	require.NoError(t, err)
	var raw []byte
	require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&raw))
	target, err := decodeVPN(raw)
	require.NoError(t, err)
	require.True(t, target.Native.Enabled)
	require.EqualValues(t, 5, *target.Native.Devices)
	require.Equal(t, boundaryAt, *target.Native.Expiry)
	require.True(t, v.Next.Period.End.After(*target.Native.Expiry))
	p := transitionFixture(t, f.a, f.now)
	*f.now = boundaryAt
	rows, err := p.ScanDue(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, f.a.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&raw))
	target, err = decodeVPN(raw)
	require.NoError(t, err)
	require.EqualValues(t, 3, *target.Native.Devices)
	var end time.Time
	require.NoError(t, f.a.db.QueryRow(`SELECT ends_at FROM device_extensions WHERE source_order=$1`, draft.ID).Scan(&end))
	require.Equal(t, boundaryAt, end)
}
func TestTransitionSQLDefaultDatabaseClockAndQueueBinding(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	p, err := NewTransitionProcessor(f.a)
	require.NoError(t, err)
	f.a.now = func() time.Time { panic("process clock must not be used after DB clock binding") }
	at, err := f.a.readTime(ctx)
	require.NoError(t, err)
	require.False(t, at.IsZero())
	require.Equal(t, time.UTC, at.Location())
	require.Zero(t, at.Nanosecond()%1000)
	require.True(t, p.OwnsQueue(f.q))
	require.False(t, p.OwnsQueue(&VPNQueue{periods: &PeriodAllocator{}}))
	_, err = NewTransitionProcessor(f.a)
	require.Error(t, err)
	_, err = p.ScanDue(ctx, 0)
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
}

func TestTransitionSQLExpiredDeliveryDoesNotSpinSourceAcknowledgement(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	for _, identity := range []string{f.ordinary, f.bypass} {
		_, err := f.q.RunOnce(ctx, identity)
		require.NoError(t, err)
	}
	v, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	p := transitionFixture(t, f.a, f.now)
	*f.now = v.Current.Period.End.Add(time.Second)
	require.NoError(t, p.Advance(ctx, f.q, 10, 2))
	due, err := f.q.Due(ctx, 100)
	require.NoError(t, err)
	require.Empty(t, due, "expired source has no activation to acknowledge forever")
	var enabled int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_projection WHERE desired->'native'->>'enabled'='true'`).Scan(&enabled))
	require.Zero(t, enabled)
}
