package r1profile

import (
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"remnawave-fusion/internal/httputil"
)

type statsWindow struct {
	currentStart  time.Time
	currentEnd    time.Time
	previousStart time.Time
	previousEnd   time.Time
}

func readStatsWindow(db *sql.DB, period string) (statsWindow, error) {
	var q string
	switch period {
	case "day":
		q = `WITH t AS (SELECT clock_timestamp() AS n) SELECT date_trunc('day',n),n,date_trunc('day',n)-interval '1 day',date_trunc('day',n) FROM t`
	case "month":
		q = `WITH t AS (SELECT clock_timestamp() AS n) SELECT date_trunc('month',n),n,date_trunc('month',n)-interval '1 month',date_trunc('month',n) FROM t`
	case "half_year":
		q = `WITH t AS (SELECT clock_timestamp() AS n) SELECT n-interval '6 months',n,n-interval '12 months',n-interval '6 months' FROM t`
	case "year":
		q = `WITH t AS (SELECT clock_timestamp() AS n) SELECT date_trunc('year',n),n,date_trunc('year',n)-interval '1 year',date_trunc('year',n) FROM t`
	default:
		return statsWindow{}, sql.ErrNoRows
	}
	var w statsWindow
	err := db.QueryRow(q).Scan(&w.currentStart, &w.currentEnd, &w.previousStart, &w.previousEnd)
	return w, err
}

func aggregateStatsWindow(r *sql.DB, w statsWindow) (revenue, revenueDiff, users, usersDiff float64, err error) {
	var currentMinor, previousMinor string
	var currentUsers, previousUsers int64
	err = r.QueryRow(`SELECT
 COALESCE((SELECT sum(amount_minor)::text FROM financial_events WHERE kind='paid' AND paid_at >= $1 AND paid_at < $2),'0'),
 COALESCE((SELECT sum(amount_minor)::text FROM financial_events WHERE kind='paid' AND paid_at >= $3 AND paid_at < $4),'0'),
 (SELECT count(*) FROM users WHERE created_at >= $1 AND created_at < $2),
 (SELECT count(*) FROM users WHERE created_at >= $3 AND created_at < $4)`, w.currentStart, w.currentEnd, w.previousStart, w.previousEnd).
		Scan(&currentMinor, &previousMinor, &currentUsers, &previousUsers)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	current, err := strconv.ParseFloat(currentMinor, 64)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	previous, err := strconv.ParseFloat(previousMinor, 64)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	return current / 100, (current - previous) / 100, float64(currentUsers), float64(currentUsers - previousUsers), nil
}

func (s *CanonicalIngress) adminStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	db := s.security.DB()
	var total, active int64
	var revenueMinor string
	err := db.QueryRowContext(r.Context(), `SELECT
 (SELECT count(*) FROM users),
 (SELECT count(*) FROM users u WHERE u.access_state='enabled' AND EXISTS (
   SELECT 1 FROM access_periods p WHERE p.user_id=u.id AND p.starts_at<=clock_timestamp() AND p.ends_at>clock_timestamp()
 )),
	COALESCE((SELECT sum(amount_minor)::text FROM financial_events WHERE kind='paid'),'0')`).Scan(&total, &active, &revenueMinor)
	if err != nil {
		unavailable(w)
		return
	}
	revenue, err := strconv.ParseFloat(revenueMinor, 64)
	if err != nil {
		unavailable(w)
		return
	}
	out := map[string]any{
		"total_users": total, "active_users": active,
		"total_revenue": revenue / 100,
	}
	for _, period := range []string{"day", "month", "half_year", "year"} {
		window, e := readStatsWindow(db, period)
		if e != nil {
			unavailable(w)
			return
		}
		revenue, revenueDiff, users, usersDiff, e := aggregateStatsWindow(db, window)
		if e != nil {
			unavailable(w)
			return
		}
		out[period] = map[string]any{"revenue": revenue, "revenue_diff": revenueDiff, "users": users, "users_diff": usersDiff}
	}
	httputil.RespondJSON(w, http.StatusOK, out)
}
