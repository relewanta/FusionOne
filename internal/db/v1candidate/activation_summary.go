package v1candidate

import (
	"context"
	"database/sql"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"time"
)

// ActivationSummary is a privacy-minimal export of existing canonical records.
// These are independent stage volumes in [from,to), not a joined user cohort or
// conversion rate. No new tracker, identifiers, event store or retention policy.
// Provisioning confirmation never asserts a working client tunnel.
type ActivationSource struct {
	Source   string `json:"source"`
	Accounts string `json:"accounts"`
}

type ActivationSummary struct {
	SignupSources           []ActivationSource  `json:"signup_sources"`
	SchemaVersion           int                 `json:"schema_version"`
	From                    time.Time           `json:"from"`
	To                      time.Time           `json:"to"`
	AsOf                    time.Time           `json:"as_of"`
	Timezone                string              `json:"timezone"`
	Scope                   string              `json:"scope"`
	SourceAttribution       string              `json:"source_attribution"`
	SignupAccounts          string              `json:"signup_accounts"`
	ConsentAccounts         string              `json:"consent_accounts"`
	CheckoutOrders          string              `json:"checkout_orders"`
	PaidOrders              string              `json:"paid_orders"`
	FirstProvisionedPeriods string              `json:"first_provisioned_periods"`
	WorkingTunnelAccounts   *string             `json:"working_tunnel_accounts"`
	WorkingTunnelEvidence   string              `json:"working_tunnel_evidence"`
	CheckoutChannels        []ActivationChannel `json:"checkout_channels"`
}
type ActivationChannel struct {
	Channel string `json:"channel"`
	Orders  string `json:"orders"`
}

func (s *OwnerOperations) Activation(ctx context.Context, from, to time.Time) (ActivationSummary, error) {
	var out ActivationSummary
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
	out = ActivationSummary{SchemaVersion: 1, From: from.UTC(), To: to.UTC(), AsOf: now, Timezone: "UTC", Scope: "canonical_independent_stage_volumes", SourceAttribution: "UNAVAILABLE", WorkingTunnelEvidence: "UNVERIFIED"}
	// Server financial source uniqueness is the paid-event authority. No client
	// click/retry, payment attempt, status guess or refund creates another paid order.
	var web, mini, telegram, operator string
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*)::text FROM users WHERE created_at >= $1 AND created_at < $2),
 (SELECT count(DISTINCT user_id)::text FROM benefit_consents WHERE accepted_at >= $1 AND accepted_at < $2),
 (SELECT count(*)::text FROM orders WHERE created_at >= $1 AND created_at < $2),
 (SELECT count(DISTINCT order_id)::text FROM financial_events WHERE kind='paid' AND COALESCE(payment_confirmed_at,paid_at) >= $1 AND COALESCE(payment_confirmed_at,paid_at) < $2),
 (SELECT count(*)::text FROM access_periods WHERE activation_confirmed_at >= $1 AND activation_confirmed_at < $2),
 count(*) FILTER(WHERE channel='web')::text,count(*) FILTER(WHERE channel='miniapp')::text,
 count(*) FILTER(WHERE channel='telegram')::text,count(*) FILTER(WHERE channel='operator')::text
 FROM orders WHERE created_at >= $1 AND created_at < $2`, out.From, out.To).Scan(&out.SignupAccounts, &out.ConsentAccounts, &out.CheckoutOrders, &out.PaidOrders, &out.FirstProvisionedPeriods, &web, &mini, &telegram, &operator)
	if err != nil {
		return ActivationSummary{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.source,count(u.id)::text FROM (VALUES('email_otp'),('telegram_assertion'),('unknown')) v(source) LEFT JOIN users u ON COALESCE(u.signup_source,'unknown')=v.source AND u.created_at>=$1 AND u.created_at<$2 GROUP BY v.source ORDER BY v.source`, out.From, out.To)
	if err != nil {
		return ActivationSummary{}, err
	}
	out.SignupSources = []ActivationSource{}
	for rows.Next() {
		var row ActivationSource
		if err = rows.Scan(&row.Source, &row.Accounts); err != nil {
			rows.Close()
			return ActivationSummary{}, err
		}
		out.SignupSources = append(out.SignupSources, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return ActivationSummary{}, err
	}
	out.CheckoutChannels = []ActivationChannel{{"web", web}, {"miniapp", mini}, {"telegram", telegram}, {"operator", operator}}
	if err = tx.Commit(); err != nil {
		return ActivationSummary{}, err
	}
	return out, nil
}
