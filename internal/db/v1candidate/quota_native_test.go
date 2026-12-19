package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/traffic"
)

type quotaNativeFixture struct {
	db                                          *sql.DB
	s                                           *QuotaStore
	d                                           *DraftStore
	q                                           *VPNQueue
	driver                                      *queueFixtureDriver
	now                                         *time.Time
	owner, ordinary, bypass, epoch, bypassOrder string
	ordinaryCommand                             DraftCommand
}

func drainQuotaFixture(t *testing.T, f *quotaNativeFixture) {
	t.Helper()
	ctx := context.Background()
	for step := 0; step < 24; step++ {
		ids, err := f.q.Due(ctx, 100)
		require.NoError(t, err)
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			_, err = f.q.RunOnce(ctx, id)
			require.NoError(t, err)
		}
		*f.now = f.now.Add(time.Second)
	}
	t.Fatal("synthetic queue did not drain within bound")
}
func quotaNativeSetup(t *testing.T) quotaNativeFixture {
	t.Helper()
	db, s, d, c, now := paidQuotaFixture(t)
	ctx := context.Background()
	_, err := s.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	s.SetCounterAuthority(quotaFixtureAuthority{})
	require.NoError(t, s.SetNativeSquads([]uuid.UUID{uuid.MustParse(id(90))}))
	f := quotaNativeFixture{db: db, s: s, d: d, now: now, owner: c.OwnerID, ordinary: id(2607), bypass: id(2608), epoch: id(2609), bypassOrder: c.ID}
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(TRUE,$1,FALSE,$2,1)`, f.epoch, *now)
	exec(t, db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:quota-native:ordinary','current'),($3,$2,'bypass',1,'fixture:quota-native:bypass','current')`, f.ordinary, c.OwnerID, f.bypass)
	exec(t, db, `UPDATE bypass_accounts SET remote_identity=$2 WHERE user_id=$1`, c.OwnerID, f.bypass)
	reader, err := NewCatalogReader(ctx, db)
	require.NoError(t, err)
	terms, err := reader.Select(ctx, id(2))
	require.NoError(t, err)
	f.ordinaryCommand = DraftCommand{ID: id(2600), OwnerID: c.OwnerID, OfferID: id(2), SelectedTermsHash: terms.Hash(), Channel: "web", Devices: 4}
	_, err = d.CreateOrdinary(ctx, f.ordinaryCommand)
	require.NoError(t, err)
	*now = now.Add(3 * time.Second)
	paidPeriodSource(t, db, d, f.ordinaryCommand, *now, 2601)
	_, err = NewDeviceAdmissionStore(s.a, deviceFixtureAuthority{})
	require.NoError(t, err)
	f.driver = &queueFixtureDriver{now: now}
	f.q, err = NewVPNQueue(ctx, s.a, VPNQueuePolicy{Lease: 10 * time.Second, RetryDelay: time.Second}, f.driver)
	require.NoError(t, err)
	_, err = s.a.AllocatePaid(ctx, f.ordinaryCommand.ID, c.OwnerID)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	return f
}
func quotaEvidence(f quotaNativeFixture, epoch, gen, raw, period, limit int64, ref string) QuotaObservation {
	return QuotaObservation{QuotaCounterScope: QuotaCounterScope{f.owner, f.bypass, f.epoch, epoch, gen}, Reference: "fixture_counter_" + ref, ObservedAt: *f.now, Sample: traffic.CounterSample{IdentityEpoch: epoch, Generation: gen, RawLifetime: raw, PeriodCounter: period, NativeLimit: limit}}
}
func plannedQuota(t *testing.T, f quotaNativeFixture) VPNDesired {
	t.Helper()
	var raw []byte
	require.NoError(t, f.db.QueryRow(`SELECT desired FROM vpn_projection WHERE identity_id=$1`, f.bypass).Scan(&raw))
	v, err := decodeVPN(raw)
	require.NoError(t, err)
	return v
}

func TestQuotaNativeSQLPlanDeliveryExpiryRenewal(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	plan := plannedQuota(t, f)
	require.True(t, plan.Native.Enabled)
	require.EqualValues(t, 10_000_000_000, *plan.Native.TrafficLimitBytes)
	require.Equal(t, "NO_RESET", plan.Native.TrafficStrategy)
	require.EqualValues(t, 4, *plan.Native.Devices)
	var status string
	require.NoError(t, f.db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.bypassOrder).Scan(&status))
	require.Equal(t, "fulfilled", status)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 3_000_000_000, 3_000_000_000, 10_000_000_000, "used3"), false)
	require.NoError(t, err)
	v, err := f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	*f.now = v.Current.Period.End
	_, err = f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.False(t, plannedQuota(t, f).Native.Enabled)
	var credited, used int64
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credited, &used))
	require.EqualValues(t, 7_000_000_000, credited-used)
	command := f.ordinaryCommand
	command.ID = id(2620)
	_, err = f.d.CreateOrdinary(ctx, command)
	require.NoError(t, err)
	*f.now = f.now.Add(3 * time.Second)
	paidPeriodSource(t, f.db, f.d, command, *f.now, 2621)
	_, err = f.s.a.AllocatePaid(ctx, command.ID, f.owner)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	plan = plannedQuota(t, f)
	require.True(t, plan.Native.Enabled)
	require.EqualValues(t, 10_000_000_000, *plan.Native.TrafficLimitBytes, "period counter3 +retained remainder7")
	require.NoError(t, f.db.QueryRow(`SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.owner).Scan(&credited, &used))
	require.EqualValues(t, 7_000_000_000, credited-used)
}

func TestQuotaNativeSQLCloseTopupOverrunAndSanctionedReissue(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	_, err := f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 0, 0, 0, 0, "open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 12_000_000_000, 12_000_000_000, 10_000_000_000, "old_overrun"), false)
	require.NoError(t, err)
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	drainQuotaFixture(t, &f)
	_, err = f.s.ObserveCounter(ctx, quotaEvidence(f, 1, 1, 12_000_000_000, 12_000_000_000, 10_000_000_000, "old_closed"), true)
	require.NoError(t, err)
	quote, err := f.d.BypassQuote(ctx, id(90))
	require.NoError(t, err)
	command := BypassDraftCommand{ID: id(2700), OwnerID: f.owner, PackageID: id(90), SelectionHash: quote.Hash(), Channel: "web"}
	draft, err := f.d.CreateBypass(ctx, command)
	require.NoError(t, err)
	*f.now = f.now.Add(3 * time.Second)
	exec(t, f.db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal','CONFIRMED')`, id(2701), command.ID, f.owner, id(2701))
	exec(t, f.db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB','fixture-paid-topup','{"synthetic":true}','fixture',$6,$7,$8)`, id(2702), command.ID, f.owner, id(2701), draft.Quote.Snapshot().AmountMinor, f.now.Add(-2*time.Second), f.now.Add(-time.Second), *f.now)
	exec(t, f.db, `UPDATE orders SET status='paid' WHERE id=$1`, command.ID)
	exec(t, f.db, `INSERT INTO fulfillment_jobs VALUES($1,$2,$3,'pending',NULL,NULL,$4,$4)`, command.ID, f.owner, id(2702), *f.now)
	_, err = f.s.GrantPaid(ctx, command.ID, f.owner)
	require.NoError(t, err)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 1, 1, 12_000_000_000, 12_000_000_000, 10_000_000_000, "new_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.EqualValues(t, 22_000_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes, "old overrun2 does not debit new10")
	require.NoError(t, f.s.RequestCounterClose(ctx, f.owner))
	drainQuotaFixture(t, &f)
	closed := quotaEvidence(f, 1, 2, 12_000_000_000, 12_000_000_000, 22_000_000_000, "new_closed")
	_, err = f.s.ObserveCounter(ctx, closed, true)
	require.NoError(t, err)
	oldID := f.bypass
	newID := id(2710)
	exec(t, f.db, `UPDATE remote_identities SET state='retired' WHERE id=$1`, oldID)
	exec(t, f.db, `INSERT INTO remote_identities VALUES($1,$2,'bypass',2,'fixture:quota-native:replacement','current')`, newID, f.owner)
	_, err = f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	closed.Reference = "fixture_counter_reissue"
	closed.ObservedAt = *f.now
	closed.ReplacementID = newID
	c, err := f.s.ReissueCounter(ctx, closed)
	require.NoError(t, err)
	require.EqualValues(t, 12_000_000_000, c.Offset)
	require.EqualValues(t, 10_000_000_000, c.Billable)
	require.EqualValues(t, 2_000_000_000, c.Overrun)
	f.bypass = newID
	drainQuotaFixture(t, &f)
	_, err = f.s.OpenGeneration(ctx, quotaEvidence(f, 2, 2, 0, 0, 0, "replacement_open"))
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	require.EqualValues(t, 10_000_000_000, *plannedQuota(t, f).Native.TrafficLimitBytes)
	_, err = f.s.ObserveCounter(ctx, closed, false)
	require.ErrorIs(t, err, ErrCounterStale)
}

func TestQuotaNativeSQLNilAuthorityPendingProofAndUnknown(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	v := quotaEvidence(f, 1, 0, 0, 0, 0, "open")
	f.s.SetCounterAuthority(nil)
	_, err := f.s.OpenGeneration(ctx, v)
	require.ErrorIs(t, err, ErrCounterProof)
	f.s.SetCounterAuthority(quotaFixtureAuthority{})
	exec(t, f.db, `UPDATE bypass_accounts SET applied_state='unknown' WHERE user_id=$1`, f.owner)
	_, err = f.s.OpenGeneration(ctx, v)
	require.ErrorIs(t, err, ErrQuotaBarrier)
	exec(t, f.db, `UPDATE bypass_accounts SET applied_state='paused' WHERE user_id=$1`, f.owner)
	exec(t, f.db, `UPDATE vpn_projection SET desired_generation=desired_generation+1 WHERE identity_id=$1`, f.bypass)
	_, err = f.s.OpenGeneration(ctx, v)
	require.ErrorIs(t, err, ErrCounterProof)
	drainQuotaFixture(t, &f)
	v.ObservedAt = *f.now
	_, err = f.s.OpenGeneration(ctx, v)
	require.NoError(t, err)
	drainQuotaFixture(t, &f)
	f.s.SetCounterAuthority(nil)
	_, err = f.s.a.ReadTerms(ctx, f.owner)
	require.NoError(t, err)
	require.False(t, plannedQuota(t, f).Native.Enabled)
	// Native quota is serialized as an exact decimal string, never float64.
	raw, err := json.Marshal(VPNNativeTarget{TrafficLimitBytes: new(int64)})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"traffic_limit_bytes":"0"`)
}
