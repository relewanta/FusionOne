package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func financeFixture(t *testing.T, db *sql.DB, d *DraftStore, a *PeriodAllocator, now *time.Time) (*OwnerOperations, context.Context, *salesFixtureAuthority) {
	t.Helper()
	sales, owner, guard := fixtureSales(t, db, now)
	reads, err := NewOrderReads(a, d)
	require.NoError(t, err)
	ops, err := NewOwnerOperations(reads, sales)
	require.NoError(t, err)
	return ops, owner, guard
}

func TestFinancialSummarySQLUnknownProviderTimeUsesLabeledConfirmation(t *testing.T) {
	db, money, provider, command, _, now, _ := moneyFixture(t)
	_, err := money.RecordVerified(t.Context(), verifiedMoney(t, money, provider, command), ServerPaidTime{})
	require.NoError(t, err)
	allocator, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	ops, owner, _ := financeFixture(t, db, money.journal.drafts, allocator, now)
	view, err := ops.FinanceIncludingTest(owner, *now, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, "204", view.GrossCollectedMinor)
	require.Equal(t, "provider_time_or_first_confirmation", view.PaidTimeBasis)
	previous, err := ops.FinanceIncludingTest(owner, now.Add(-time.Second), *now)
	require.NoError(t, err)
	require.Equal(t, "0", previous.GrossCollectedMinor, "upper bound is exclusive")
}

func TestFinancialSummarySQLCashWindowRefundAuthorityAndRights(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 68001)
	current, err := a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(t.Context(), boundary(current, *now))
	require.NoError(t, err)
	next := c
	next.ID = id(68010)
	paidPeriodSource(t, db, d, next, *now, 68011)
	future, err := a.AllocatePaid(t.Context(), next.ID, next.OwnerID)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, id(68040))
	exec(t, db, `INSERT INTO access_periods(id,user_id,source_kind,source_ref,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,allocated_starts_at,allocated_ends_at,activation_confirmed_at,anchor_version,revision,state)
SELECT $1,$2,'trial','fixture-trial','fixture','fixture',duration_days,policy_snapshot,policy_hash,schema_version,base_devices,0,starts_at,ends_at,allocated_starts_at,allocated_ends_at,activation_confirmed_at,anchor_version,revision,'active' FROM access_periods WHERE id=$3`, id(68041), id(68040), current.ID)
	var paid int64
	require.NoError(t, db.QueryRow(`SELECT amount_minor FROM financial_events WHERE id=$1`, id(68002)).Scan(&paid))
	exec(t, db, `INSERT INTO refund_requests(id,paid_event_id,order_id,user_id,amount_minor,request_ref,external_ref,operator,reason,state) VALUES($1,$2,$3,$4,70,'fixture-confirmed','fixture-confirmed','fixture','fixture','confirmed'),($5,$2,$3,$4,100,'fixture-requested',NULL,'fixture','fixture','requested')`, id(68020), id(68002), c.ID, c.OwnerID, id(68021))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) VALUES($1,$2,$3,$4,'refund',70,'RUB','fixture-refund','{"synthetic_only":true}','fixture',$5,$5)`, id(68022), c.ID, c.OwnerID, id(68001), *now)
	ops, owner, guard := financeFixture(t, db, d, a, now)
	start := now.Add(-2 * time.Second)
	end := now.Add(time.Microsecond)
	v, err := ops.FinanceIncludingTest(owner, start.In(time.FixedZone("fixture", 10800)), end)
	require.NoError(t, err)
	require.Equal(t, strconv.FormatInt(paid*2, 10), v.GrossCollectedMinor)
	require.Equal(t, "70", v.ConfirmedRefundsMinor)
	require.Equal(t, "100", v.PendingRefundMinor)
	require.Equal(t, strconv.FormatInt(paid*2-70, 10), *v.NetCollectedMinor)
	require.Nil(t, v.FeesMinor)
	require.Nil(t, v.NetSettlementMinor)
	require.Equal(t, "UNRECONCILED", v.StatementReconciliation)
	require.EqualValues(t, 1, v.ActivePaidAccounts)
	require.EqualValues(t, 1, v.ActiveTrialAccounts)
	require.EqualValues(t, 1, v.FuturePaidPeriods)
	require.Equal(t, strconv.FormatInt(int64(future.Period.End.Sub(future.Period.Start)/time.Second), 10)+".000000", v.FuturePaidSeconds)
	require.Equal(t, "UTC", v.Timezone)
	require.Equal(t, "RUB", v.Currency)
	require.Equal(t, time.UTC, v.From.Location())
	before, err := ops.FinanceIncludingTest(owner, start, *now)
	require.NoError(t, err)
	require.Equal(t, "0", before.ConfirmedRefundsMinor)
	only, err := ops.FinanceIncludingTest(owner, *now, end)
	require.NoError(t, err)
	require.Equal(t, "0", only.GrossCollectedMinor)
	require.Equal(t, "-70", *only.NetCollectedMinor)
	_, err = ops.FinanceIncludingTest(owner, end, start)
	require.Error(t, err)
	_, err = ops.FinanceIncludingTest(owner, start, start)
	require.Error(t, err)
	_, err = ops.FinanceIncludingTest(owner, start.Add(time.Nanosecond), end)
	require.Error(t, err)
	*now = current.Period.End
	owner = salesOwner(*now)
	expired, err := ops.FinanceIncludingTest(owner, start, end)
	require.NoError(t, err)
	require.Zero(t, expired.ActivePaidAccounts)
	require.Zero(t, expired.ActiveTrialAccounts)
	mod := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "mod", Role: "moderator"})
	_, err = ops.FinanceIncludingTest(mod, start, end)
	require.ErrorIs(t, err, actor.ErrForbidden)
	guard.revoked = true
	_, err = ops.FinanceIncludingTest(owner, start, end)
	require.ErrorIs(t, err, actor.ErrForbidden)
}

func TestFinancialSummarySQLExactBeyondInt64AndUnclassifiedMoney(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	paidPeriodSource(t, db, d, c, *now, 68101)
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) SELECT md5('fixture-adjustment-'||g)::uuid,$1,$2,$3,'adjustment',9007199254740991,'RUB','fixture-adjustment-'||g,'{"synthetic_only":true}','fixture',$4,$4 FROM generate_series(1,2000) g`, c.ID, c.OwnerID, id(68101), *now)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	v, err := ops.FinanceIncludingTest(owner, now.Add(-time.Hour), now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, "18014398509481982000", v.UnclassifiedAdjustmentsMinor)
	require.Nil(t, v.NetCollectedMinor, "unclassified money cannot silently become net collected")
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"18014398509481982000"`)
	for _, private := range []string{"evidence", "merchant", "source_ref", "snapshot", "@"} {
		require.NotContains(t, string(raw), private)
	}
}

func TestFinancialSummarySQLPaidBytesSurviveNoOrdinaryAndExcludeFree(t *testing.T) {
	db, q, d, c, now := paidQuotaFixture(t)
	_, err := q.GrantPaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	var credited int64
	require.NoError(t, db.QueryRow(`SELECT credited_bytes FROM bypass_grants WHERE source_order=$1`, c.ID).Scan(&credited))
	exec(t, db, `UPDATE bypass_grants SET allocated_used_bytes=100,refunded_unused_bytes=50 WHERE source_order=$1`, c.ID)
	exec(t, db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','fixture-free',900,0,0,'fixture','fixture')`, id(68201), c.OwnerID)
	ops, owner, _ := financeFixture(t, db, d, q.a, now)
	v, err := ops.FinanceIncludingTest(owner, now.Add(-time.Hour), now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, strconv.FormatInt(credited-150, 10), v.OutstandingPaidBytes)
	require.Zero(t, v.ActivePaidAccounts)
	require.Zero(t, v.ActiveTrialAccounts)
	*now = now.Add(400 * 24 * time.Hour)
	owner = salesOwner(*now)
	after, err := ops.FinanceIncludingTest(owner, now.Add(-time.Hour), now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, v.OutstandingPaidBytes, after.OutstandingPaidBytes)
}
