package v1candidate

import (
	"context"
	"database/sql"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

// All amounts are decimal kopeck strings: SUM(bigint) may exceed int64 or the
// browser's safe integer range. Fees/settlement stay unknown without statements.
type FinancialSummary struct {
	DataScope              string          `json:"data_scope"`
	RealPayingAccounts     int64           `json:"real_paying_accounts"`
	Settings               FinanceSettings `json:"settings"`
	EstimatedFeesMinor     *string         `json:"estimated_fees_minor"`
	EstimatedExpensesMinor *string         `json:"estimated_expenses_minor"`
	EstimatedBalanceMinor  *string         `json:"estimated_balance_minor"`

	SchemaVersion                int       `json:"schema_version"`
	Currency                     string    `json:"currency"`
	Timezone                     string    `json:"timezone"`
	PaidTimeBasis                string    `json:"paid_time_basis"`
	From                         time.Time `json:"from"`
	To                           time.Time `json:"to"`
	AsOf                         time.Time `json:"as_of"`
	GrossCollectedMinor          string    `json:"gross_collected_minor"`
	ConfirmedRefundsMinor        string    `json:"confirmed_refunds_minor"`
	PaidLessRefundsMinor         string    `json:"paid_less_refunds_minor"`
	UnclassifiedAdjustmentsMinor string    `json:"unclassified_adjustments_minor"`
	NetCollectedMinor            *string   `json:"net_collected_minor"`
	FeesMinor                    *string   `json:"fees_minor"`
	NetSettlementMinor           *string   `json:"net_settlement_minor"`
	StatementReconciliation      string    `json:"statement_reconciliation"`
	PendingRefundMinor           string    `json:"pending_refund_minor"`
	ActivePaidAccounts           int64     `json:"active_paid_accounts"`
	ActiveTrialAccounts          int64     `json:"active_trial_accounts"`
	FuturePaidPeriods            int64     `json:"future_paid_periods"`
	FuturePaidSeconds            string    `json:"future_paid_seconds"`
	OutstandingPaidBytes         string    `json:"outstanding_paid_bytes"`
}

// Finance reads one consistent local snapshot. Current/future rights and paid
// byte obligations are as-of gauges, not revenue or evidence of a working tunnel.
func (s *OwnerOperations) Finance(ctx context.Context, from, to time.Time) (FinancialSummary, error) {
	return s.finance(ctx, from, to, false)
}
func (s *OwnerOperations) FinanceIncludingTest(ctx context.Context, from, to time.Time) (FinancialSummary, error) {
	return s.finance(ctx, from, to, true)
}
func (s *OwnerOperations) finance(ctx context.Context, from, to time.Time, includeTest bool) (FinancialSummary, error) {
	var out FinancialSummary
	if actor.FromContext(ctx).Authorize(actor.Owner, "") != nil {
		return out, actor.ErrForbidden
	}
	if from.IsZero() || to.IsZero() || !to.After(from) || from.Year() < 1 || to.Year() > 9999 || from.Nanosecond()%1000 != 0 || to.Nanosecond()%1000 != 0 {
		return out, orderdraft.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tx, err := s.sales.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	now := s.sales.now().UTC().Truncate(time.Microsecond)
	if _, err = s.sales.authorize(ctx, tx, now); err != nil {
		return out, err
	}
	out = FinancialSummary{SchemaVersion: 1, Currency: "RUB", Timezone: "UTC", PaidTimeBasis: "provider_time_or_first_confirmation", From: from.UTC(), To: to.UTC(), AsOf: now, StatementReconciliation: "UNRECONCILED"}
	out.DataScope = "real"
	if includeTest {
		out.DataScope = "including_test"
	}
	var adjustmentCount int64
	err = tx.QueryRowContext(ctx, `WITH real_orders AS (
 SELECT DISTINCT a.order_id FROM payment_attempts a WHERE a.provider='platega' AND a.merchant<>'90000000-0000-4000-8000-000000000001' AND NOT EXISTS(SELECT 1 FROM finance_test_orders t WHERE t.order_id=a.order_id)
), cash AS (
 SELECT COALESCE(sum(amount_minor) FILTER(WHERE kind='paid'),0) paid,
 COALESCE(sum(amount_minor) FILTER(WHERE kind='refund'),0) refunded,
 COALESCE(sum(amount_minor) FILTER(WHERE kind='adjustment'),0) adjusted,
 count(*) FILTER(WHERE kind='adjustment') adjustment_count
 FROM financial_events WHERE ($4 OR order_id IN (SELECT order_id FROM real_orders)) AND COALESCE(paid_at,payment_confirmed_at,refund_confirmed_at) >= $1 AND COALESCE(paid_at,payment_confirmed_at,refund_confirmed_at) < $2
), rights AS (
 SELECT count(DISTINCT user_id) FILTER(WHERE source_kind='paid' AND state='active' AND starts_at <= $3 AND ends_at > $3) active_paid,
 count(DISTINCT user_id) FILTER(WHERE source_kind='trial' AND state='active' AND starts_at <= $3 AND ends_at > $3) active_trial,
 count(*) FILTER(WHERE source_kind='paid' AND state IN ('active','future','pending_activation') AND starts_at > $3) future_count,
 COALESCE(sum(EXTRACT(EPOCH FROM ends_at-starts_at)) FILTER(WHERE source_kind='paid' AND state IN ('active','future','pending_activation') AND starts_at > $3),0) future_seconds FROM access_periods WHERE $4 OR source_order IN (SELECT order_id FROM real_orders) OR source_kind='trial' AND NOT EXISTS(SELECT 1 FROM payment_attempts a WHERE a.user_id=access_periods.user_id AND (a.provider<>'platega' OR a.merchant='90000000-0000-4000-8000-000000000001'))
), bytes AS (
 SELECT COALESCE(sum(credited_bytes::numeric-allocated_used_bytes-refunded_unused_bytes),0) outstanding FROM bypass_grants WHERE source_kind='paid' AND ($4 OR source_order IN (SELECT order_id FROM real_orders))
), pending AS (
 SELECT COALESCE(sum(amount_minor),0) amount FROM refund_requests WHERE state IN ('requested','unknown') AND ($4 OR order_id IN (SELECT order_id FROM real_orders))
)
SELECT cash.paid::text,cash.refunded::text,(cash.paid-cash.refunded)::text,cash.adjusted::text,cash.adjustment_count,
pending.amount::text,rights.active_paid,rights.active_trial,rights.future_count,rights.future_seconds::text,bytes.outstanding::text
FROM cash CROSS JOIN rights CROSS JOIN bytes CROSS JOIN pending`, out.From, out.To, now, includeTest).Scan(
		&out.GrossCollectedMinor, &out.ConfirmedRefundsMinor, &out.PaidLessRefundsMinor, &out.UnclassifiedAdjustmentsMinor, &adjustmentCount,
		&out.PendingRefundMinor, &out.ActivePaidAccounts, &out.ActiveTrialAccounts, &out.FuturePaidPeriods, &out.FuturePaidSeconds, &out.OutstandingPaidBytes)
	if err != nil {
		return FinancialSummary{}, err
	}
	err = tx.QueryRowContext(ctx, `SELECT count(DISTINCT f.user_id) FROM financial_events f JOIN payment_attempts a ON a.id=f.attempt_id WHERE f.kind='paid' AND a.provider='platega' AND a.merchant<>'90000000-0000-4000-8000-000000000001' AND NOT EXISTS(SELECT 1 FROM finance_test_orders t WHERE t.order_id=f.order_id) AND f.amount_minor>(SELECT COALESCE(sum(r.amount_minor),0) FROM financial_events r WHERE r.order_id=f.order_id AND r.kind='refund') AND (EXISTS(SELECT 1 FROM access_periods p WHERE p.source_order=f.order_id AND p.state='active' AND p.starts_at<=$1 AND p.ends_at>$1) OR EXISTS(SELECT 1 FROM bypass_grants g WHERE g.source_order=f.order_id AND g.credited_bytes>g.allocated_used_bytes+g.refunded_unused_bytes))`, now).Scan(&out.RealPayingAccounts)
	if err != nil {
		return FinancialSummary{}, err
	}
	if adjustmentCount == 0 {
		net := out.PaidLessRefundsMinor
		out.NetCollectedMinor = &net
	}
	if err = financeEstimates(ctx, tx, &out); err != nil {
		return FinancialSummary{}, err
	}
	if err = tx.Commit(); err != nil {
		return FinancialSummary{}, err
	}
	return out, nil
}
