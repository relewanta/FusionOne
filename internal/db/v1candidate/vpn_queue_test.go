package v1candidate

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

// Synthetic terminal authority only. These SQL tests attest no Panel/Node.
type queueFixtureDriver struct {
	mu               sync.Mutex
	now              *time.Time
	unknown, getOnly bool
	writes, resolves int
}

func (d *queueFixtureDriver) Ready(context.Context) error { return nil }
func (d *queueFixtureDriver) receipt(s VPNWriteScope) VPNCompletion {
	return VPNCompletion{RegistryRevision: s.Desired.RegistryRevision, RegistryHash: s.Desired.RegistryHash, ReadbackKnown: true, Kind: "fixture_verified_terminal", Reference: "fixture_terminal_" + s.AttemptID, TerminalAt: *d.now, ObservedAt: *d.now, Observed: s.Desired.Native}
}
func (d *queueFixtureDriver) Write(_ context.Context, s VPNWriteScope) (VPNCompletion, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writes++
	if d.unknown {
		return VPNCompletion{}, errors.New("fixture_response_lost")
	}
	return d.receipt(s), nil
}
func (d *queueFixtureDriver) Resolve(_ context.Context, s VPNWriteScope) (VPNCompletion, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.resolves++
	c := d.receipt(s)
	if d.getOnly {
		c.Kind = "matching_GET_only"
	}
	return c, nil
}
func (d *queueFixtureDriver) VerifyCompletion(s VPNWriteScope, c VPNCompletion) error {
	if c.Kind != "fixture_verified_terminal" || c.Reference != "fixture_terminal_"+s.AttemptID {
		return ErrVPNTerminal
	}
	return nil
}

type queueFixture struct {
	a                       *PeriodAllocator
	drafts                  *DraftStore
	q                       *VPNQueue
	driver                  *queueFixtureDriver
	c                       DraftCommand
	now                     *time.Time
	ordinary, bypass, epoch string
}

func newQueueFixture(t *testing.T, allocate bool) queueFixture {
	return newQueueFixtureDevices(t, allocate, 4)
}

func newQueueFixtureDevices(t *testing.T, allocate bool, devices int64) queueFixture {
	t.Helper()
	db, d, c, now, _ := periodFixture(t)
	c.Devices = devices
	ctx := context.Background()
	_, err := d.CreateOrdinary(ctx, c)
	require.NoError(t, err)
	*now = now.Add(3 * time.Second)
	paidPeriodSource(t, db, d, c, *now, 3001)
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, periodFixtureAuthority{}, nil)
	require.NoError(t, err)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	driver := &queueFixtureDriver{now: now}
	q, err := NewVPNQueue(ctx, a, VPNQueuePolicy{Lease: 10 * time.Second, RetryDelay: time.Second}, driver)
	require.NoError(t, err)
	f := queueFixture{a: a, drafts: d, q: q, driver: driver, c: c, now: now, ordinary: uuid.NewString(), bypass: uuid.NewString(), epoch: uuid.NewString()}
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,FALSE,$2,1)`, f.epoch, *now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture/ordinary/1','current'),($3,$2,'bypass',1,'fixture/bypass/1','current')`, f.ordinary, c.OwnerID, f.bypass)
	if allocate {
		_, err = a.AllocatePaid(ctx, c.ID, c.OwnerID)
		require.NoError(t, err)
	}
	return f
}
func TestVPNQueueSQLAtomicMutationEnqueueAndAllModeActivation(t *testing.T) {
	f := newQueueFixture(t, false)
	db := f.a.db
	ctx := context.Background()
	exec(t, db, `CREATE FUNCTION fixture_enqueue_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_enqueue_fault BEFORE INSERT ON vpn_projection FOR EACH ROW EXECUTE FUNCTION fixture_enqueue_fault()`)
	_, err := f.a.AllocatePaid(ctx, f.c.ID, f.c.OwnerID)
	require.Error(t, err)
	var periods, queued, events int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM vpn_projection),(SELECT count(*) FROM financial_events)`).Scan(&periods, &queued, &events))
	require.Zero(t, periods)
	require.Zero(t, queued)
	require.Equal(t, 1, events)
	reject(t, db, `INSERT INTO remote_identities VALUES($1,$2,'bypass',1,'fixture/ordinary/1','retired')`, uuid.NewString(), f.c.OwnerID)
	var oldOutbox, oldReconcile bool
	require.NoError(t, db.QueryRow(`SELECT to_regclass('vpn_sync_outbox') IS NOT NULL,to_regclass('vpn_reconcile') IS NOT NULL`).Scan(&oldOutbox, &oldReconcile))
	require.False(t, oldOutbox)
	require.False(t, oldReconcile, "R1 candidate has only vpn_projection")
	exec(t, db, `DROP TRIGGER fixture_enqueue_fault ON vpn_projection`)
	_, err = f.a.AllocatePaid(ctx, f.c.ID, f.c.OwnerID)
	require.NoError(t, err)
	applied, err := f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	ready, err := f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready, "one caller-picked identity is not enough")
	applied, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	require.True(t, applied)
	ready, err = f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, ready)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.c.ID).Scan(&status))
	require.Equal(t, "fulfilled", status)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM vpn_projection`).Scan(&n))
	require.Equal(t, 2, n)
	f.q.driver = nil
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnavailable)
}
func TestRenewalSQLSameSettingsExtendNativeAndFulfillOnce(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := t.Context()
	db := f.a.db

	applied, err := f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	current, err := f.a.ReadTerms(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "active", current.Current.State)
	oldExpiry := current.Current.Period.End

	renewal := f.c
	renewal.ID = id(3030)
	paidPeriodSource(t, db, f.drafts, renewal, *f.now, 3031)
	period, err := f.a.AllocatePaid(ctx, renewal.ID, renewal.OwnerID)
	require.NoError(t, err)
	require.Equal(t, oldExpiry, period.Period.Start)
	newExpiry := oldExpiry.Add(time.Duration(period.Period.Days) * 24 * time.Hour)
	require.Equal(t, newExpiry, period.Period.End)

	checkOrder := func(order, job string) {
		t.Helper()
		var status, fulfillment string
		require.NoError(t, db.QueryRow(`SELECT o.status,j.state FROM orders o JOIN fulfillment_jobs j ON j.order_id=o.id WHERE o.id=$1`, renewal.ID).Scan(&status, &fulfillment))
		require.Equal(t, order, status)
		require.Equal(t, job, fulfillment)
	}
	checkOrder("purchased_scheduled", "purchased_scheduled")
	terms, err := f.a.ReadTerms(ctx, renewal.OwnerID)
	require.NoError(t, err)
	require.Equal(t, oldExpiry, terms.Current.Period.End)
	require.Equal(t, newExpiry, *terms.SubscriptionExpiry)

	applied, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	checkOrder("fulfilled", "applied")
	var expiry time.Time
	require.NoError(t, db.QueryRow(`SELECT (applied_proof->'observed'->>'expiry')::timestamptz FROM vpn_projection WHERE identity_id=$1 AND desired_generation=applied_generation`, f.ordinary).Scan(&expiry))
	require.Equal(t, newExpiry, expiry)

	replayed, err := f.a.AllocatePaid(ctx, renewal.ID, renewal.OwnerID)
	require.NoError(t, err)
	require.Equal(t, period.ID, replayed.ID)
	terms, err = f.a.ReadTerms(ctx, renewal.OwnerID)
	require.NoError(t, err)
	require.Equal(t, newExpiry, *terms.SubscriptionExpiry)
	require.Equal(t, "future", terms.NextPaid.State)
	checkOrder("fulfilled", "applied")
	var paid, periods, notices int
	require.NoError(t, db.QueryRow(`SELECT
		(SELECT count(*) FROM financial_events WHERE order_id=$1 AND kind='paid'),
		(SELECT count(*) FROM access_periods WHERE source_order=$1),
		(SELECT count(*) FROM notification_outbox WHERE event_key='r1-payment:'||$1::text)`, renewal.ID).Scan(&paid, &periods, &notices))
	require.Equal(t, 1, paid)
	require.Equal(t, 1, periods)
	require.Equal(t, 1, notices)
}

func TestVPNQueueSQLUnknownRestartLeaseGETAndLateGeneration(t *testing.T) {
	f := newQueueFixture(t, true)
	// Leave a deterministic retry window for the restart-before-lease assertion;
	// slow PostgreSQL runners can otherwise cross the one-second default while
	// rebuilding the process fixtures, correctly allowing the automatic retry.
	f.q.policy.RetryDelay = 5 * time.Second
	ctx := context.Background()
	f.driver.unknown = true
	_, err := f.q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnknown)
	// Recreate process state, without dropping/reinstalling any persisted row.
	a, err := NewPeriodAllocator(ctx, f.a.db, func() time.Time { return *f.now }, nil, nil)
	require.NoError(t, err)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	q, err := NewVPNQueue(ctx, a, f.q.policy, f.driver)
	require.NoError(t, err)
	_, err = q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNBusy)
	require.Equal(t, 1, f.driver.writes)
	// A source revision must wake reconciliation so the old remote write is
	// observed before the latest desired generation can be applied.
	exec(t, f.a.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.getOnly = true
	_, err = q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNTerminal, "matching GET cannot clear unresolved operation")
	require.Equal(t, 1, f.driver.writes)
	var open int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM vpn_write_attempts WHERE phase IN ('inflight','unknown')`).Scan(&open))
	require.Equal(t, 1, open)
	*f.now = f.now.Add(11 * time.Second)
	f.driver.getOnly = false
	f.driver.unknown = false
	applied, err := q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.False(t, applied, "old active completion cannot acknowledge newer banned target")
	require.Equal(t, 1, f.driver.writes)
	applied, err = q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 2, f.driver.writes)
	applied, err = q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	require.True(t, applied)
	revoked, err := q.RevokeComplete(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, revoked)
	retired := uuid.NewString()
	exec(t, f.a.db, `INSERT INTO remote_identities VALUES($1,$2,'ordinary',1,'fixture/old/1','retired')`, retired, f.c.OwnerID)
	revoked, err = q.RevokeComplete(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, revoked, "retired identity cannot disappear from revoke proof")
	_, err = q.RunOnce(ctx, retired)
	require.NoError(t, err)
	revoked, err = q.RevokeComplete(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, revoked)
}
func TestVPNQueueSQLConcurrentClaimAndEpochFences(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	var wg sync.WaitGroup
	out := make(chan error, 2)
	tokens := make(chan VPNWriteScope, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; s, err := f.q.Claim(ctx, f.ordinary); tokens <- s; out <- err }()
	}
	close(start)
	wg.Wait()
	close(out)
	close(tokens)
	ok, busy := 0, 0
	for err := range out {
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrVPNBusy)
			busy++
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, busy)
	var token VPNWriteScope
	for s := range tokens {
		if s.snapshotHash != "" {
			token = s
		}
	}
	failed := f.driver.receipt(token)
	failed.ReadbackKnown = false
	applied, err := f.q.Complete(ctx, token, failed)
	require.NoError(t, err)
	require.False(t, applied, "verified terminal failure clears hazard without granting applied")
	*f.now = f.now.Add(time.Second)
	replacement, err := f.q.Claim(ctx, f.ordinary)
	require.NoError(t, err)
	require.NotEqual(t, token.AttemptID, replacement.AttemptID)
	token = replacement
	*f.now = f.now.Add(11 * time.Second)
	resolver, err := f.q.Claim(ctx, f.ordinary)
	require.NoError(t, err)
	require.Equal(t, token.AttemptID, resolver.AttemptID)
	require.NotEqual(t, token.LeaseToken, resolver.LeaseToken)
	applied, err = f.q.Complete(ctx, token, f.driver.receipt(token))
	require.NoError(t, err)
	require.False(t, applied, "stale lease cannot acknowledge even the same desired generation")
	exec(t, f.a.db, `UPDATE remote_identities SET epoch=epoch+1 WHERE id=$1`, f.ordinary)
	applied, err = f.q.Complete(ctx, resolver, f.driver.receipt(resolver))
	require.NoError(t, err)
	require.False(t, applied, "old identity epoch cannot acknowledge new scope")
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	newEpoch := uuid.NewString()
	exec(t, f.a.db, `UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=TRUE,revision=revision+1`, newEpoch)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.ErrorIs(t, err, ErrVPNUnavailable)
	applied, err = f.q.Complete(ctx, token, f.driver.receipt(token))
	require.NoError(t, err)
	require.False(t, applied)
	ready, err := f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready)
	reject(t, f.a.db, `UPDATE vpn_write_attempts SET desired='{}' WHERE id=$1`, token.AttemptID)
	reject(t, f.a.db, `DELETE FROM vpn_write_attempts WHERE id=$1`, token.AttemptID)
}
func TestVPNQueueSQLSourceAckRetryAndOneCompensation(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	db := f.a.db
	original := *f.now
	*f.now = f.now.Add(2 * time.Second)
	exec(t, db, `CREATE FUNCTION fixture_source_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture_fault'; END $$; CREATE TRIGGER fixture_source_fault BEFORE INSERT ON activation_compensations FOR EACH ROW EXECUTE FUNCTION fixture_source_fault()`)
	applied, err := f.q.RunOnce(ctx, f.ordinary)
	require.Error(t, err)
	require.True(t, applied, "native completion remains durable despite source SQL error")
	var marker string
	require.NoError(t, db.QueryRow(`SELECT last_safe_error FROM vpn_projection WHERE identity_id=$1`, f.ordinary).Scan(&marker))
	require.Equal(t, "source_activation_pending", marker)
	writes := f.driver.writes
	exec(t, db, `DROP TRIGGER fixture_source_fault ON activation_compensations`)
	*f.now = f.now.Add(time.Second)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.Equal(t, writes, f.driver.writes, "source retry must not send another native write")
	var start, end time.Time
	var count int
	var delay int64
	require.NoError(t, db.QueryRow(`SELECT starts_at,ends_at FROM access_periods`).Scan(&start, &end))
	require.Equal(t, original.Add(2*time.Second), start)
	require.Equal(t, 24*time.Hour, end.Sub(start))
	ready, err := f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready, "compensated final dates need new terminal proof")
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	ready, err = f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, ready)
	require.NoError(t, db.QueryRow(`SELECT count(*),max(delay_microseconds) FROM activation_compensations`).Scan(&count, &delay))
	require.Equal(t, 1, count)
	require.EqualValues(t, 2000000, delay)
	*f.now = f.now.Add(time.Second)
	writes = f.driver.writes
	due, err := f.q.Due(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, due, "direct and bypass source acknowledgements are settled")
	for _, id := range append(due, f.ordinary, f.bypass) {
		_, err = f.q.RunOnce(ctx, id)
		require.NoError(t, err)
	}
	require.Equal(t, writes, f.driver.writes, "due worker and fast path share the same journal, no duplicate write")
}
func TestVPNQueueMigrationRetiresUnusedOutbox(t *testing.T) {
	db := testutil.Postgres(t)
	var outbox, trigger, queue bool
	require.NoError(t, db.QueryRow(`SELECT to_regclass('vpn_sync_outbox') IS NOT NULL,EXISTS(SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=current_schema() AND t.tgname='users_vpn_sync'),to_regclass('vpn_reconcile') IS NOT NULL`).Scan(&outbox, &trigger, &queue))
	require.False(t, outbox)
	require.False(t, trigger)
	require.True(t, queue, "legacy profile has one existing queue until explicit R1 cutover")
	id := uuid.NewString()
	exec(t, db, `INSERT INTO users(id) VALUES($1)`, id)
	exec(t, db, `UPDATE users SET devices_count=4 WHERE id=$1`, id)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM vpn_reconcile WHERE user_id=$1`, id).Scan(&count))
	require.Equal(t, 1, count)
}
