package repository

import (
	"context"
)

type PeriodStats struct {
	Users       int     `json:"users"`
	UsersDiff   int     `json:"users_diff"`
	Revenue     float64 `json:"revenue"`
	RevenueDiff float64 `json:"revenue_diff"`
}

type AdminStats struct {
	TotalUsers   int         `json:"total_users"`
	ActiveUsers  int         `json:"active_users"`
	TotalRevenue float64     `json:"total_revenue"`
	Day          PeriodStats `json:"day"`
	Month        PeriodStats `json:"month"`
	HalfYear     PeriodStats `json:"half_year"`
	Year         PeriodStats `json:"year"`
}

type StatsRepository interface {
	GetAdminStats(ctx context.Context) (*AdminStats, error)
}

type statsRepo struct {
	db DBTX
}

func (r *statsRepo) GetAdminStats(ctx context.Context) (*AdminStats, error) {
	// Полностью убрали расчет по transactions. Теперь считаем доходы по таблице payments со статусами 'paid' и 'fulfilled'.
	query := `
		WITH user_metrics AS (
			SELECT
				COUNT(*) AS total_users,
				COUNT(*) FILTER (WHERE is_active = TRUE AND expire_at > NOW()) AS active_users,
				COUNT(*) FILTER (WHERE created_at >= CURRENT_DATE) AS u_day_curr,
				COUNT(*) FILTER (WHERE created_at >= CURRENT_DATE - INTERVAL '1 day' AND created_at < CURRENT_DATE) AS u_day_prev,
				COUNT(*) FILTER (WHERE created_at >= date_trunc('month', NOW())) AS u_month_curr,
				COUNT(*) FILTER (WHERE created_at >= date_trunc('month', NOW() - INTERVAL '1 month') AND created_at < date_trunc('month', NOW())) AS u_month_prev,
				COUNT(*) FILTER (WHERE created_at >= NOW() - INTERVAL '6 months') AS u_half_curr,
				COUNT(*) FILTER (WHERE created_at >= NOW() - INTERVAL '12 months' AND created_at < NOW() - INTERVAL '6 months') AS u_half_prev,
				COUNT(*) FILTER (WHERE created_at >= date_trunc('year', NOW())) AS u_year_curr,
				COUNT(*) FILTER (WHERE created_at >= date_trunc('year', NOW() - INTERVAL '1 year') AND created_at < date_trunc('year', NOW())) AS u_year_prev
			FROM users
		),
		payment_metrics AS (
			SELECT
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled')), 0) AS total_revenue,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= CURRENT_DATE), 0) AS p_day_curr,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= CURRENT_DATE - INTERVAL '1 day' AND paid_at < CURRENT_DATE), 0) AS p_day_prev,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= date_trunc('month', NOW())), 0) AS p_month_curr,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= date_trunc('month', NOW() - INTERVAL '1 month') AND paid_at < date_trunc('month', NOW())), 0) AS p_month_prev,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= NOW() - INTERVAL '6 months'), 0) AS p_half_curr,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= NOW() - INTERVAL '12 months' AND paid_at < NOW() - INTERVAL '6 months'), 0) AS p_half_prev,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= date_trunc('year', NOW())), 0) AS p_year_curr,
				COALESCE(SUM(amount) FILTER (WHERE status IN ('paid', 'provisioning', 'fulfilled') AND paid_at >= date_trunc('year', NOW() - INTERVAL '1 year') AND paid_at < date_trunc('year', NOW())), 0) AS p_year_prev
			FROM payments
		)
		SELECT
			u.total_users, u.active_users,
			p.total_revenue,
			u.u_day_curr, (u.u_day_curr - u.u_day_prev) AS u_day_diff,
			p.p_day_curr, (p.p_day_curr - p.p_day_prev) AS p_day_diff,
			u.u_month_curr, (u.u_month_curr - u.u_month_prev) AS u_month_diff,
			p.p_month_curr, (p.p_month_curr - p.p_month_prev) AS p_month_diff,
			u.u_half_curr, (u.u_half_curr - u.u_half_prev) AS u_half_diff,
			p.p_half_curr, (p.p_half_curr - p.p_half_prev) AS p_half_diff,
			u.u_year_curr, (u.u_year_curr - u.u_year_prev) AS u_year_diff,
			p.p_year_curr, (p.p_year_curr - p.p_year_prev) AS p_year_diff
		FROM user_metrics u, payment_metrics p;
	`

	var s AdminStats
	err := r.db.QueryRowContext(ctx, query).Scan(
		&s.TotalUsers, &s.ActiveUsers, &s.TotalRevenue,
		&s.Day.Users, &s.Day.UsersDiff, &s.Day.Revenue, &s.Day.RevenueDiff,
		&s.Month.Users, &s.Month.UsersDiff, &s.Month.Revenue, &s.Month.RevenueDiff,
		&s.HalfYear.Users, &s.HalfYear.UsersDiff, &s.HalfYear.Revenue, &s.HalfYear.RevenueDiff,
		&s.Year.Users, &s.Year.UsersDiff, &s.Year.Revenue, &s.Year.RevenueDiff,
	)
	if err != nil {
		return nil, err
	}

	return &s, nil
}
