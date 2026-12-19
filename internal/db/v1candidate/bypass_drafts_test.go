package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

func seedBypassPackage(t *testing.T, db *sql.DB, amount int64) {
	t.Helper()
	exec(t, db, `INSERT INTO bypass_packages(id,revision,bytes,price_minor,currency,rounding_policy,psp_minimum_minor,squad_uuids,sale_state) VALUES($1,1,10000000000,$2,'RUB','half_up',1,$3,'available')`, id(90), amount, `["10000000-0000-0000-0000-000000000090"]`)
	exec(t, db, `UPDATE bypass_admin_config SET enabled=TRUE WHERE singleton`)
}
func bypassDraftFixture(t *testing.T) (*sql.DB, *DraftStore, BypassDraftCommand, *time.Time) {
	t.Helper()
	db, _, d, c, now := draftFixture(t)
	seedBypassPackage(t, db, 101)
	q, err := d.BypassQuote(context.Background(), id(90))
	require.NoError(t, err)
	return db, d, BypassDraftCommand{ID: id(2100), OwnerID: c.OwnerID, PackageID: id(90), SelectionHash: q.Hash(), Channel: "miniapp"}, now
}
func TestBypassDraftSQLFrozenExactOwnedAndRecovery(t *testing.T) {
	db, d, c, _ := bypassDraftFixture(t)
	ctx := context.Background()
	first, err := d.CreateBypass(ctx, c)
	require.NoError(t, err)
	require.Equal(t, "bypass_pack", first.Quote.Snapshot().Kind)
	require.EqualValues(t, 101, first.Quote.Snapshot().AmountMinor)
	exec(t, db, `UPDATE bypass_packages SET price_minor=999,revision=revision+1,sale_state='retired'`)
	replay, err := d.CreateBypass(ctx, c)
	require.NoError(t, err)
	require.Equal(t, first.Quote.Hash(), replay.Quote.Hash())
	exec(t, db, `DELETE FROM bypass_packages`)
	prepared, err := d.PreparedForNewAttempt(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	v := prepared.UnverifiedServerContext()
	require.EqualValues(t, 101, v.AmountMinor)
	require.EqualValues(t, 1, v.Quantity)
	q, err := orderdraft.Restore(v.Snapshot, v.SnapshotHash)
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, q.Snapshot().Bypass.Bytes)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(d)
	require.NoError(t, err)
	a, err := j.Claim(ctx, AttemptCommand{ID: id(2101), OrderID: c.ID, OwnerID: c.OwnerID, Provider: "fixture", Merchant: "fixture", SnapshotHash: first.Quote.Hash()})
	require.NoError(t, err)
	require.True(t, a.Fresh)
	_, err = d.Read(ctx, c.ID, userB)
	require.ErrorIs(t, err, orderdraft.ErrUnavailable)
}
func TestBypassDraftSQLConcurrentReplayAndCurrentSafety(t *testing.T) {
	db, d, c, _ := bypassDraftFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := d.CreateBypass(ctx, c); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM orders WHERE kind='bypass_pack'`).Scan(&count))
	require.Equal(t, 1, count)
	exec(t, db, `UPDATE inbound_policy_checks SET state='quarantined',reason='synthetic_drift'`)
	_, err := d.CreateBypass(ctx, c)
	require.NoError(t, err, "own replay is not a new sale")
	_, err = d.PreparedForNewAttempt(ctx, c.ID, c.OwnerID)
	require.ErrorIs(t, err, ErrInboundUnsafe)
	c.ID = id(2102)
	_, err = d.CreateBypass(ctx, c)
	require.ErrorIs(t, err, ErrInboundUnsafe)
}
func TestBypassCheckoutSQLExactPaymentCreatesOneSourceNoRights(t *testing.T) {
	db, checkout, j, ordinary, sim, _, now := checkoutFixture(t, true)
	ctx := context.Background()
	old, err := j.drafts.Read(ctx, ordinary.OrderID, ordinary.OwnerID)
	require.NoError(t, err)
	seedBypassPackage(t, db, old.Quote.Snapshot().AmountMinor)
	quote, err := j.drafts.BypassQuote(ctx, id(90))
	require.NoError(t, err)
	c := BypassDraftCommand{ID: id(2103), OwnerID: ordinary.OwnerID, PackageID: id(90), SelectionHash: quote.Hash(), Channel: "web"}
	draft, err := j.drafts.CreateBypass(ctx, c)
	require.NoError(t, err)
	cmd := AttemptCommand{ID: id(2104), OrderID: draft.ID, OwnerID: c.OwnerID, Provider: ordinary.Provider, Merchant: ordinary.Merchant, SnapshotHash: draft.Quote.Hash()}
	invoice, err := checkout.Open(ctx, cmd)
	require.NoError(t, err)
	require.Equal(t, checkoutTx, invoice.ExternalTx)
	m, err := NewMoneyStore(j)
	require.NoError(t, err)
	provider := checkout.provider.(*payment.ExactPlatega)
	sim.mode.Store("confirmed")
	paid := now.Add(time.Second)
	*now = now.Add(5 * time.Second)
	status := verifiedMoney(t, m, provider, cmd)
	result, err := m.RecordVerified(ctx, status, ServerPaidTime{Provider: cmd.Provider, Merchant: cmd.Merchant, Transaction: checkoutTx, Reference: "fixture_only_verified_paid_time", PaidAt: paid, Known: true})
	require.NoError(t, err)
	require.NotEmpty(t, result.EventID)
	_, err = m.RecordVerified(ctx, status, ServerPaidTime{Provider: cmd.Provider, Merchant: cmd.Merchant, Transaction: checkoutTx, Reference: "fixture_only_verified_paid_time", PaidAt: paid, Known: true})
	require.NoError(t, err)
	events, jobs, rights := moneyCounts(t, db)
	require.Equal(t, 1, events)
	require.Equal(t, 1, jobs)
	require.Zero(t, rights)
	var grants int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants`).Scan(&grants))
	require.Zero(t, grants, "money event is not fulfillment")
	a, err := NewPeriodAllocator(ctx, db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	quota, err := NewQuotaStore(ctx, a)
	require.NoError(t, err)
	grant, err := quota.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.EqualValues(t, 10_000_000_000, grant.Bytes)
	replay, err := quota.GrantPaid(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, grant.ID, replay.ID)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM bypass_grants`).Scan(&grants))
	require.Equal(t, 1, grants)

	var raw []byte
	require.NoError(t, db.QueryRow(`SELECT snapshot FROM orders WHERE id=$1`, c.ID).Scan(&raw))
	require.True(t, json.Valid(raw))
}

func TestBypassQuotaSchemaSourceGuards(t *testing.T) {
	db, _, c, _ := bypassDraftFixture(t)
	exec(t, db, `INSERT INTO bypass_accounts(user_id,credited_bytes,billable_used_bytes,raw_highwater,counter_offset,counter_epoch,quota_generation,applied_state) VALUES($1,10,0,0,0,1,0,'paused')`, c.OwnerID)
	reject(t, db, `UPDATE bypass_accounts SET raw_highwater=1 WHERE user_id=$1`, c.OwnerID)
	reject(t, db, `UPDATE bypass_accounts SET billable_used_bytes=1 WHERE user_id=$1`, c.OwnerID)
	exec(t, db, `INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','synthetic-only',10,3,0,'fixture','not-real-authority')`, id(2105), c.OwnerID)
	reject(t, db, `UPDATE bypass_grants SET credited_bytes=11 WHERE id=$1`, id(2105))
	reject(t, db, `UPDATE bypass_grants SET allocated_used_bytes=2 WHERE id=$1`, id(2105))
	reject(t, db, `DELETE FROM bypass_grants WHERE id=$1`, id(2105))
	var sequence int64
	require.NoError(t, db.QueryRow(`SELECT credit_sequence FROM bypass_grants WHERE id=$1`, id(2105)).Scan(&sequence))
	require.Positive(t, sequence)
}
