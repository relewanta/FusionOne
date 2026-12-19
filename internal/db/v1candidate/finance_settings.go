package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrFinanceConflict = errors.New("finance_settings_conflict")

type FinanceExpense struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	AmountMinor string     `json:"amount_minor"`
	Cadence     string     `json:"cadence"`
	Enabled     bool       `json:"enabled"`
	RecordedAt  *time.Time `json:"recorded_at,omitempty"`
}
type FinanceSettings struct {
	Revision      int64            `json:"revision,string"`
	EffectiveAt   *time.Time       `json:"effective_at"`
	PlategaFeeBPS int              `json:"platega_fee_bps"`
	Expenses      []FinanceExpense `json:"expenses"`
}

func financeDefaults() FinanceSettings {
	return FinanceSettings{PlategaFeeBPS: 700, Expenses: []FinanceExpense{
		{ID: "00000000-0000-4000-8000-000000000101", Label: "Сервер 1", AmountMinor: "36000", Cadence: "monthly", Enabled: true},
		{ID: "00000000-0000-4000-8000-000000000102", Label: "Сервер 2", AmountMinor: "36000", Cadence: "monthly", Enabled: true},
		{ID: "00000000-0000-4000-8000-000000000103", Label: "Remnawave Panel", AmountMinor: "15000", Cadence: "monthly", Enabled: true},
	}}
}
func readFinanceSettings(ctx context.Context, tx *sql.Tx) (FinanceSettings, error) {
	out := financeDefaults()
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT revision,effective_at,platega_fee_bps,expenses FROM finance_settings ORDER BY revision DESC LIMIT 1`).Scan(&out.Revision, &out.EffectiveAt, &out.PlategaFeeBPS, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if out.EffectiveAt != nil {
		at := out.EffectiveAt.UTC()
		out.EffectiveAt = &at
	}
	if err = json.Unmarshal(raw, &out.Expenses); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT expense_id,incurred_at FROM finance_expense_charges`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at time.Time
		if err = rows.Scan(&id, &at); err != nil {
			return out, err
		}
		for i := range out.Expenses {
			if out.Expenses[i].ID == id {
				at = at.UTC()
				out.Expenses[i].RecordedAt = &at
			}
		}
	}
	return out, rows.Err()
}

func (s *OwnerOperations) FinanceSettings(ctx context.Context) (FinanceSettings, error) {
	tx, err := s.sales.db.BeginTx(ctx, nil)
	if err != nil {
		return FinanceSettings{}, err
	}
	defer tx.Rollback()
	if _, err = s.sales.authorize(ctx, tx, s.sales.now().UTC()); err != nil {
		return FinanceSettings{}, err
	}
	out, err := readFinanceSettings(ctx, tx)
	if err != nil {
		return FinanceSettings{}, err
	}
	return out, tx.Commit()
}

// CAS plus an append-only effective date preserves estimates for previous cash.
// Repeating the same successful save returns its revision without a new row.
func (s *OwnerOperations) SaveFinanceSettings(ctx context.Context, c FinanceSettings) (FinanceSettings, error) {
	if actor.FromContext(ctx).Authorize(actor.Owner, "") != nil {
		return FinanceSettings{}, actor.ErrForbidden
	}
	if c.Revision < 0 || c.Revision == 9223372036854775807 || c.EffectiveAt != nil || c.PlategaFeeBPS < 0 || c.PlategaFeeBPS > 10000 {
		return FinanceSettings{}, orderdraft.ErrInvalid
	}
	if c.Expenses == nil || len(c.Expenses) > 100 {
		return FinanceSettings{}, orderdraft.ErrInvalid
	}
	ids := map[string]bool{}
	for _, e := range c.Expenses {
		parsed, err := uuid.Parse(e.ID)
		if err != nil || parsed.String() != e.ID || parsed == uuid.Nil || ids[e.ID] || e.RecordedAt != nil || strings.TrimSpace(e.Label) != e.Label || utf8.RuneCountInString(e.Label) < 1 || utf8.RuneCountInString(e.Label) > 80 || strings.ContainsAny(e.Label, "\n\r\x00") || e.Cadence != "monthly" && e.Cadence != "once" {
			return FinanceSettings{}, orderdraft.ErrInvalid
		}
		ids[e.ID] = true
		n, err := strconv.ParseInt(e.AmountMinor, 10, 64)
		if err != nil || n < 0 || n > 100000000000 || strconv.FormatInt(n, 10) != e.AmountMinor {
			return FinanceSettings{}, orderdraft.ErrInvalid
		}
	}
	tx, err := s.sales.db.BeginTx(ctx, nil)
	if err != nil {
		return FinanceSettings{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:finance-settings',0))`); err != nil {
		return FinanceSettings{}, err
	}
	now := s.sales.now().UTC().Truncate(time.Microsecond)
	p, err := s.sales.authorize(ctx, tx, now)
	if err != nil {
		return FinanceSettings{}, err
	}
	previous, err := readFinanceSettings(ctx, tx)
	if err != nil {
		return FinanceSettings{}, err
	}
	comparable := append([]FinanceExpense{}, previous.Expenses...)
	for i := range comparable {
		comparable[i].RecordedAt = nil
	}
	if previous.Revision == c.Revision+1 && previous.PlategaFeeBPS == c.PlategaFeeBPS && reflect.DeepEqual(comparable, c.Expenses) {
		return previous, tx.Commit()
	}
	for _, e := range c.Expenses {
		var amount string
		err := tx.QueryRowContext(ctx, `SELECT amount_minor::text FROM finance_expense_charges WHERE expense_id=$1`, e.ID).Scan(&amount)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return FinanceSettings{}, err
		}
		if err == nil && (e.Cadence != "once" || e.AmountMinor != amount) {
			return FinanceSettings{}, orderdraft.ErrInvalid
		}
	}
	if previous.Revision != c.Revision || previous.EffectiveAt != nil && !now.After(*previous.EffectiveAt) {
		return FinanceSettings{}, ErrFinanceConflict
	}
	c.Revision++
	c.EffectiveAt = &now
	raw, err := json.Marshal(c.Expenses)
	if err != nil {
		return FinanceSettings{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO finance_settings(revision,effective_at,platega_fee_bps,expenses,actor) VALUES($1,$2,$3,$4,$5)`, c.Revision, now, c.PlategaFeeBPS, string(raw), p.ID)
	if err != nil {
		return FinanceSettings{}, err
	}
	for _, e := range c.Expenses {
		if e.Cadence == "once" && e.Enabled {
			if _, err = tx.ExecContext(ctx, `INSERT INTO finance_expense_charges(expense_id,settings_revision,incurred_at,amount_minor,label) VALUES($1,$2,$3,$4,$5) ON CONFLICT(expense_id) DO NOTHING`, e.ID, c.Revision, now, e.AmountMinor, e.Label); err != nil {
				return FinanceSettings{}, err
			}
		}
	}
	out, err := readFinanceSettings(ctx, tx)
	if err != nil {
		return FinanceSettings{}, err
	}
	return out, tx.Commit()
}

// Estimates use exact PostgreSQL numeric arithmetic; decimal fractions of a
// kopeck are retained for display. This is not the provider's rounding policy.
func financeEstimates(ctx context.Context, tx *sql.Tx, out *FinancialSummary) error {
	var err error
	if _, err = tx.ExecContext(ctx, `SET LOCAL TIME ZONE 'UTC'`); err != nil {
		return err
	}
	out.Settings, err = readFinanceSettings(ctx, tx)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `WITH cash AS (
 SELECT f.amount_minor,a.provider,COALESCE(f.paid_at,f.payment_confirmed_at) at
 FROM financial_events f JOIN payment_attempts a ON a.id=f.attempt_id
 WHERE ($3 OR (a.provider='platega' AND a.merchant<>'90000000-0000-4000-8000-000000000001' AND NOT EXISTS(SELECT 1 FROM finance_test_orders t WHERE t.order_id=f.order_id))) AND f.kind='paid' AND COALESCE(f.paid_at,f.payment_confirmed_at)>=$1 AND COALESCE(f.paid_at,f.payment_confirmed_at)<$2
 ), fees AS (
 SELECT c.*,s.platega_fee_bps FROM cash c LEFT JOIN LATERAL
 (SELECT platega_fee_bps FROM finance_settings WHERE effective_at<=c.at ORDER BY effective_at DESC LIMIT 1) s ON true
 ) SELECT CASE WHEN count(*) FILTER(WHERE provider<>'platega' OR platega_fee_bps IS NULL)>0 THEN NULL ELSE COALESCE(sum(round(amount_minor::numeric*platega_fee_bps/10000)),0)::text END FROM fees`, out.From, out.To, out.DataScope == "including_test").Scan(&out.EstimatedFeesMinor)
	if err != nil {
		return err
	}
	// Calendar-month estimates retain the effective configuration for each segment.
	return tx.QueryRowContext(ctx, `WITH versions AS (
 SELECT *,lead(effective_at,1,$2) OVER(ORDER BY effective_at) until FROM finance_settings WHERE effective_at<$2
 ), segments AS (
 SELECT GREATEST(v.effective_at,$1,m.month) lo,LEAST(v.until,$2,m.month+interval '1 month') hi,
 EXTRACT(EPOCH FROM m.month+interval '1 month'-m.month) month_seconds,
 (SELECT COALESCE(sum((e->>'amount_minor')::numeric),0) FROM jsonb_array_elements(v.expenses) e WHERE e->>'cadence'='monthly' AND (e->>'enabled')::boolean) monthly
 FROM versions v CROSS JOIN LATERAL generate_series(date_trunc('month',GREATEST(v.effective_at,$1)),LEAST(v.until,$2),interval '1 month') m(month)
 ), total AS (
 SELECT CASE WHEN NOT EXISTS(SELECT 1 FROM finance_settings WHERE effective_at<=$1) THEN NULL
 ELSE round(COALESCE(sum(monthly*EXTRACT(EPOCH FROM hi-lo)/month_seconds) FILTER(WHERE hi>lo),0))+(SELECT COALESCE(sum(amount_minor::numeric),0) FROM finance_expense_charges WHERE incurred_at>=$1 AND incurred_at<$2) END expenses FROM segments
 ) SELECT expenses::text,CASE WHEN $3::numeric IS NULL OR $4::numeric IS NULL OR expenses IS NULL THEN NULL ELSE ($3::numeric-$4::numeric-expenses)::text END FROM total`, out.From, out.To, out.NetCollectedMinor, out.EstimatedFeesMinor).Scan(&out.EstimatedExpensesMinor, &out.EstimatedBalanceMinor)
}
