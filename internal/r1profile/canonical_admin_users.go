package r1profile

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
)

func adminUserListQuery(db *sql.DB, q, status string, limit, offset int) ([]map[string]any, int64, error) {
	filter := `($1='' OR u.id::text ILIKE '%'||$1||'%' OR COALESCE(u.verified_email,'') ILIKE '%'||$1||'%' OR COALESCE(u.tg_username,'') ILIKE '%'||$1||'%' OR COALESCE(u.telegram_id::text,'') ILIKE '%'||$1||'%')
	 AND ($2='all' OR ($2='active' AND u.access_state='enabled' AND COALESCE(p.expiry_at,'-infinity'::timestamptz)>clock_timestamp()) OR ($2='inactive' AND (u.access_state<>'enabled' OR COALESCE(p.expiry_at,'-infinity'::timestamptz)<=clock_timestamp())))`
	var total int64
	if err := db.QueryRow(`SELECT count(*) FROM users u LEFT JOIN account_entitlement_projection p ON p.user_id=u.id WHERE `+filter, q, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.Query(`SELECT u.id::text,u.verified_email,u.tg_username,u.telegram_id,u.access_state,p.expiry_at,COALESCE(p.devices,0),u.revision,
 (u.access_state='enabled' AND COALESCE(p.expiry_at,'-infinity'::timestamptz)>clock_timestamp())
 FROM users u LEFT JOIN account_entitlement_projection p ON p.user_id=u.id WHERE `+filter+`
 ORDER BY u.created_at DESC,u.id DESC LIMIT $3 OFFSET $4`, q, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0, limit)
	for rows.Next() {
		var id, state string
		var email, username sql.NullString
		var telegram sql.NullInt64
		var expiry sql.NullTime
		var devices, revision int64
		var active bool
		if err := rows.Scan(&id, &email, &username, &telegram, &state, &expiry, &devices, &revision, &active); err != nil {
			return nil, 0, err
		}
		var expiryValue any
		if expiry.Valid {
			expiryValue = expiry.Time.UTC()
		}
		var tgID int64
		if telegram.Valid {
			tgID = telegram.Int64
		}
		out = append(out, map[string]any{
			"id": id, "revision": revision, "telegram_id": tgID,
			"email": email.String, "username": username.String, "expire_at": expiryValue,
			"is_active": active, "devices": devices,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *CanonicalIngress) adminUsers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "all"
	}
	if utf8.RuneCountInString(q) > 256 || (status != "all" && status != "active" && status != "inactive") {
		http.Error(w, "invalid_user_filter", http.StatusBadRequest)
		return
	}
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil && r.URL.Query().Get("page") != "" {
		http.Error(w, "invalid_page", http.StatusBadRequest)
		return
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil && r.URL.Query().Get("limit") != "" {
		http.Error(w, "invalid_limit", http.StatusBadRequest)
		return
	}
	if page < 1 {
		page = 1
	}
	if page > 100000 {
		http.Error(w, "invalid_page", http.StatusBadRequest)
		return
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	users, total, err := adminUserListQuery(s.security.DB(), q, status, limit, (page-1)*limit)
	if err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"data": users, "total": total, "page": page, "limit": limit})
}

func (s *CanonicalIngress) adminUserHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetAdminClaims(r.Context())
	owner := strings.TrimSpace(r.URL.Query().Get("user_id"))
	if claims == nil || s.orders == nil {
		unauthorized(w)
		return
	}
	if _, err := uuid.Parse(owner); err != nil {
		http.Error(w, "invalid_user_id", http.StatusBadRequest)
		return
	}
	rows, err := s.orders.HistoryForStaff(r.Context(), owner, 50)
	if err != nil {
		unavailable(w)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		action, description := "buy_tariff", "Оплата: "+row.Purchased.OfferID
		if row.Kind == "device_extension" {
			action, description = "buy_device", "Дополнительное устройство"
		} else if row.Kind == "bypass_pack" {
			action, description = "payment", "Оплата: bypass|"+row.Purchased.OfferID
		}
		amount := float64(0)
		typ := "action"
		switch row.Status {
		case "paid", "access_pending", "purchased_scheduled", "fulfilled":
			amount = float64(row.AmountMinor) / 100
			typ = "finance"
		}
		items = append(items, map[string]any{"type": typ, "action": action, "description": description, "amount": amount, "created_at": row.CreatedAt, "order_id": row.ID, "status": row.Status})
	}
	httputil.RespondJSON(w, http.StatusOK, items)
}
