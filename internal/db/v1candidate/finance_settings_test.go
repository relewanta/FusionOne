package v1candidate

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

func editableFinance(c FinanceSettings) FinanceSettings {
	c.EffectiveAt = nil
	c.Expenses = append([]FinanceExpense{}, c.Expenses...)
	for i := range c.Expenses {
		c.Expenses[i].RecordedAt = nil
	}
	return c
}
func TestFinanceSettingsSQLHistoryArbitraryMonthlyOnceDisableAndReplay(t *testing.T) {
	db, d, _, now, a := periodFixture(t)
	*now = time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	initial, err := ops.FinanceSettings(owner)
	require.NoError(t, err)
	require.Zero(t, initial.Revision)
	require.Equal(t, 700, initial.PlategaFeeBPS)
	require.Len(t, initial.Expenses, 3)
	initial.Expenses = append(initial.Expenses, FinanceExpense{ID: id(69001), Label: "Дополнительная услуга", AmountMinor: "2900", Cadence: "monthly", Enabled: true}, FinanceExpense{ID: id(69002), Label: "Разовая настройка", AmountMinor: "12345", Cadence: "once", Enabled: true})
	start := *now
	saved, err := ops.SaveFinanceSettings(owner, initial)
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Revision)
	require.NotNil(t, saved.Expenses[4].RecordedAt)
	replay, err := ops.SaveFinanceSettings(owner, initial)
	require.NoError(t, err)
	require.Equal(t, saved, replay)
	end := start.AddDate(0, 1, 0)
	full, err := ops.Finance(owner, start, end)
	require.NoError(t, err)
	require.Equal(t, "102245", *full.EstimatedExpensesMinor)
	require.Equal(t, "-102245", *full.EstimatedBalanceMinor)
	require.Nil(t, full.FeesMinor)
	// Effective revisions split a leap-month; disabling never reverses the one-off.
	*now = start.Add(14*24*time.Hour + 12*time.Hour)
	owner = salesOwner(*now)
	change := editableFinance(saved)
	change.PlategaFeeBPS = 750
	change.Expenses[0].AmountMinor = "40000"
	change.Expenses[3].Enabled = false
	change.Expenses[4].Enabled = false
	changed, err := ops.SaveFinanceSettings(owner, change)
	require.NoError(t, err)
	report, err := ops.Finance(owner, start, end)
	require.NoError(t, err)
	require.Equal(t, "102795", *report.EstimatedExpensesMinor, "half of 89900 + half of 91000 + immutable 12345")
	old, err := ops.Finance(owner, start, start.Add(14*24*time.Hour+12*time.Hour))
	require.NoError(t, err)
	require.Equal(t, "57295", *old.EstimatedExpensesMinor)
	*now = now.Add(time.Second)
	locked := editableFinance(changed)
	locked.Expenses[4].AmountMinor = "1"
	_, err = ops.SaveFinanceSettings(owner, locked)
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
	// A separate new one-off is charged exactly once even under parallel replay.
	changed = editableFinance(changed)
	changed.Expenses = append(changed.Expenses, FinanceExpense{ID: id(69003), Label: "Новая разовая статья", AmountMinor: "101", Cadence: "once", Enabled: true})
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := ops.SaveFinanceSettings(owner, changed); results <- err }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var count int
	var total string
	require.NoError(t, db.QueryRow(`SELECT count(*),sum(amount_minor)::text FROM finance_expense_charges`).Scan(&count, &total))
	require.Equal(t, 2, count)
	require.Equal(t, "12446", total)
	unknown, err := ops.Finance(owner, start.Add(-time.Microsecond), end)
	require.NoError(t, err)
	require.Nil(t, unknown.EstimatedExpensesMinor)
	require.Nil(t, unknown.EstimatedBalanceMinor)
	reject(t, db, `UPDATE finance_settings SET platega_fee_bps=0`)
	reject(t, db, `DELETE FROM finance_expense_charges`)
}

func TestFinanceSettingsSQLConcurrentCASAuthorityAndValidation(t *testing.T) {
	db, d, _, now, a := periodFixture(t)
	ops, owner, guard := financeFixture(t, db, d, a, now)
	base := financeDefaults()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, bps := range []int{700, 750} {
		wg.Add(1)
		go func(bps int) {
			defer wg.Done()
			c := base
			c.PlategaFeeBPS = bps
			_, err := ops.SaveFinanceSettings(owner, c)
			results <- err
		}(bps)
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, ErrFinanceConflict)
			conflict++
		}
	}
	require.Equal(t, 1, success)
	require.Equal(t, 1, conflict)
	for _, value := range []string{"-1", "01", "1.2", "100000000001", "9223372036854775808"} {
		c := editableFinance(base)
		c.Expenses[0].AmountMinor = value
		_, err := ops.SaveFinanceSettings(owner, c)
		require.ErrorIs(t, err, orderdraft.ErrInvalid)
	}
	for _, cadence := range []string{"daily", "", "yearly"} {
		c := editableFinance(base)
		c.Expenses[0].Cadence = cadence
		_, err := ops.SaveFinanceSettings(owner, c)
		require.ErrorIs(t, err, orderdraft.ErrInvalid)
	}
	c := base
	c.PlategaFeeBPS = 10001
	_, err := ops.SaveFinanceSettings(owner, c)
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
	_, err = ops.SaveFinanceSettings(t.Context(), base)
	require.ErrorIs(t, err, actor.ErrForbidden)
	guard.revoked = true
	_, err = ops.SaveFinanceSettings(owner, base)
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = ops.FinanceSettings(owner)
	require.ErrorIs(t, err, actor.ErrForbidden)
}

func TestFinanceSettingsSQLSimulatorExcludedAndFeeRounding(t *testing.T) {
	db, money, provider, c, _, now, _ := moneyFixture(t)
	a, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return *now }, nil, nil)
	require.NoError(t, err)
	ops, owner, _ := financeFixture(t, db, money.journal.drafts, a, now)
	start := *now
	_, err = ops.SaveFinanceSettings(owner, financeDefaults())
	require.NoError(t, err)
	*now = now.Add(time.Second)
	proof := verifiedMoney(t, money, provider, c)
	_, err = money.RecordVerified(t.Context(), proof, ServerPaidTime{})
	require.NoError(t, err)
	_, err = money.RecordVerified(t.Context(), proof, ServerPaidTime{})
	require.NoError(t, err)
	real, err := ops.Finance(owner, start, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, "0", real.GrossCollectedMinor)
	require.Zero(t, real.RealPayingAccounts)
	all, err := ops.FinanceIncludingTest(owner, start, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, "204", all.GrossCollectedMinor)
	require.Equal(t, "14", *all.EstimatedFeesMinor)
	require.Nil(t, all.FeesMinor)
	require.Equal(t, "including_test", all.DataScope)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM finance_test_orders WHERE order_id=$1`, c.OrderID).Scan(&count))
	require.Equal(t, 1, count)
	// Deterministic half-up is a Fusion estimate; it does not assert PSP rounding.
	for _, tc := range []struct{ amount, bps, want int }{{150, 700, 11}, {149, 700, 10}, {100, 0, 0}, {100, 10000, 100}, {9007199254740991, 700, 630503947831869}} {
		var rounded string
		require.NoError(t, db.QueryRow(`SELECT round($1::numeric*$2/10000)::text`, tc.amount, tc.bps).Scan(&rounded))
		raw, _ := json.Marshal(tc.want)
		require.Equal(t, string(raw), rounded)
	}
}

func TestFinanceSettingsUpgradeSQLHeldConcurrentPreservesHistory(t *testing.T) {
	db := previousRefundTimingDB(t)
	exec(t, db, refundTimingSQL)
	exec(t, db, callbackStatusesSQL)
	hash, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preFinanceSettingsFingerprint(), hash)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- UpgradeFinanceSettings(t.Context(), db) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false`)
	require.Error(t, UpgradeFinanceSettings(t.Context(), db))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true;ALTER TABLE users ADD COLUMN unapproved integer`)
	require.Error(t, UpgradeFinanceSettings(t.Context(), db))
}

func TestFinanceSettingsSQLRealPaidCountRefundAndHistoricalFee(t *testing.T) {
	db, d, c, now, a := periodFixture(t)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	settings, err := ops.SaveFinanceSettings(owner, financeDefaults())
	require.NoError(t, err)
	start := *now
	*now = now.Add(time.Second)
	quote, err := d.CreateOrdinary(t.Context(), c)
	require.NoError(t, err)
	amount := quote.Quote.Snapshot().AmountMinor
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status) VALUES($1,$2,$3,'platega',$4,$5,'terminal','CONFIRMED')`, id(69401), c.ID, c.OwnerID, id(69402), id(69403))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB','controlled-acceptance-paid','{"controlled_acceptance_only":true}','fixture',$6,$6)`, id(69404), c.ID, c.OwnerID, id(69401), amount, *now)
	exec(t, db, `UPDATE orders SET status='paid' WHERE id=$1`, c.ID)
	exec(t, db, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',$4,$4)`, c.ID, c.OwnerID, id(69404), *now)
	period, err := a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	_, err = a.ConfirmActivation(t.Context(), boundary(period, *now))
	require.NoError(t, err)
	payEnd := now.Add(time.Microsecond)
	before, err := ops.Finance(owner, start, payEnd)
	require.NoError(t, err)
	require.EqualValues(t, 1, before.RealPayingAccounts)
	require.EqualValues(t, 1, before.ActivePaidAccounts)
	require.Nil(t, before.FeesMinor)
	*now = now.Add(time.Second)
	change := editableFinance(settings)
	change.PlategaFeeBPS = 900
	_, err = ops.SaveFinanceSettings(owner, change)
	require.NoError(t, err)
	after, err := ops.Finance(owner, start, payEnd)
	require.NoError(t, err)
	require.Equal(t, before.EstimatedFeesMinor, after.EstimatedFeesMinor)
	exec(t, db, `INSERT INTO refund_requests(id,paid_event_id,order_id,user_id,amount_minor,request_ref,external_ref,operator,reason,state) VALUES($1,$2,$3,$4,$5,'controlled-refund','controlled-refund','fixture','controlled-acceptance','confirmed')`, id(69405), id(69404), c.ID, c.OwnerID, amount)
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) VALUES($1,$2,$3,$4,'refund',$5,'RUB','controlled-acceptance-refund','{"controlled_acceptance_only":true}','fixture',$6,$6)`, id(69406), c.ID, c.OwnerID, id(69401), amount, *now)
	refunded, err := ops.Finance(owner, start, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, "0", *refunded.NetCollectedMinor)
	require.Zero(t, refunded.RealPayingAccounts)
	require.EqualValues(t, 1, refunded.ActivePaidAccounts, "refund does not revoke VPN")
	var end time.Time
	require.NoError(t, db.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, period.ID).Scan(&end))
	require.True(t, end.Equal(period.Period.End))
	reject(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) SELECT id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at FROM financial_events WHERE id=$1`, id(69406))
}

func TestFinanceSettingsSQLNonUTCDatabaseReturnsUTC(t *testing.T) {
	db, d, _, now, a := periodFixture(t)
	db.SetMaxOpenConns(1)
	exec(t, db, `SET TIME ZONE 'Pacific/Auckland'`)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	saved, err := ops.SaveFinanceSettings(owner, financeDefaults())
	require.NoError(t, err)
	require.Equal(t, time.UTC, saved.EffectiveAt.Location())
	require.True(t, saved.EffectiveAt.Equal(*now))
	read, err := ops.FinanceSettings(owner)
	require.NoError(t, err)
	require.Equal(t, time.UTC, read.EffectiveAt.Location())
	raw, err := json.Marshal(read)
	require.NoError(t, err)
	require.Contains(t, string(raw), `Z"`)
}
