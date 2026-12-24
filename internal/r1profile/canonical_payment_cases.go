package r1profile

import (
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"time"

	"remnawave-fusion/internal/repository"
)

// Read-only operator queue. Callback evidence never grants a refund or revokes VPN.
func (s *CanonicalIngress) paymentCases(w http.ResponseWriter, r *http.Request) {
	type cursor struct {
		At time.Time `json:"at"`
		ID string    `json:"id"`
	}
	var before any
	var beforeID any
	if value := r.URL.Query().Get("cursor"); value != "" {
		var c cursor
		raw, err := base64.RawURLEncoding.DecodeString(value)
		if len(value) > 256 || err != nil || json.Unmarshal(raw, &c) != nil || c.At.IsZero() {
			http.Error(w, "invalid_cursor", 400)
			return
		}
		if _, err := uuid.Parse(c.ID); err != nil {
			http.Error(w, "invalid_cursor", 400)
			return
		}
		before = c.At
		beforeID = c.ID
	}
	tx, err := s.security.DB().BeginTx(r.Context(), nil)
	if err != nil {
		unavailable(w)
		return
	}
	defer tx.Rollback()
	if repository.AuthorizeOwnerTransaction(r.Context(), tx) != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	rows, err := tx.QueryContext(r.Context(), `SELECT cases.id,cases.status,cases.origin,cases.reason,cases.received_at,cases.refund,cases.user_id,cases.order_id,cases.transaction_id,cases.amount_minor,cases.currency,cases.assigned_to,cases.due_at,cases.overdue
	 FROM (
	 SELECT i.id,i.status,i.origin,COALESCE(i.safe_error,'') AS reason,i.received_at,i.binding->'refund_observation' AS refund,COALESCE(a.user_id::text,'') AS user_id,COALESCE(a.order_id::text,'') AS order_id,i.external_tx AS transaction_id,i.amount_minor,i.currency,
	 COALESCE(review.assigned_to,'billing_support') AS assigned_to,COALESCE(review.due_at,i.received_at+interval '24 hours') AS due_at,COALESCE(review.due_at<=clock_timestamp(),i.received_at+interval '24 hours'<=clock_timestamp()) AS overdue
	 FROM payment_inbox i
	 LEFT JOIN payment_attempts a ON a.provider=i.provider AND a.merchant=i.merchant AND a.external_tx=i.external_tx
	 LEFT JOIN LATERAL (
	  SELECT safe_diff->>'responsible' AS assigned_to,(safe_diff->>'due_at')::timestamptz AS due_at
	  FROM admin_audit WHERE action='payment_resolution_required' AND safe_diff->>'order_id'=a.order_id::text
	  ORDER BY occurred_at DESC,id DESC LIMIT 1
	 ) review ON true
	 WHERE i.state='resolution_required'
	 UNION ALL
	 SELECT a.id,'unknown','attempt_timeout','payment_attempt_requires_resolution',a.created_at,NULL::jsonb,a.user_id::text,a.order_id::text,COALESCE(a.external_tx,a.id::text),o.amount_minor,o.currency,
	 'billing_support',a.created_at+interval '24 hours',true
	 FROM payment_attempts a JOIN orders o ON o.id=a.order_id AND o.user_id=a.user_id
	 WHERE a.state IN ('creating','unknown','pending') AND a.created_at<=clock_timestamp()-interval '24 hours'
	 AND NOT EXISTS(SELECT 1 FROM payment_inbox i WHERE i.state='resolution_required' AND i.provider=a.provider AND i.merchant=a.merchant AND i.external_tx=a.external_tx AND i.external_tx IS NOT NULL)
	 ) cases
	 WHERE ($1::timestamptz IS NULL OR (cases.received_at,cases.id)<($1::timestamptz,$2::uuid))
	 ORDER BY cases.received_at DESC,cases.id DESC LIMIT 101`, before, beforeID)
	if err != nil {
		unavailable(w)
		return
	}
	type item struct {
		UserID        string          `json:"user_id"`
		OrderID       string          `json:"order_id"`
		TransactionID string          `json:"transaction_id"`
		AmountMinor   int64           `json:"amount_minor"`
		Currency      string          `json:"currency"`
		ID            string          `json:"id"`
		Status        string          `json:"status"`
		Origin        string          `json:"origin"`
		Reason        string          `json:"reason"`
		ReceivedAt    time.Time       `json:"received_at"`
		Refund        json.RawMessage `json:"refund,omitempty"`
		AssignedTo    string          `json:"assigned_to"`
		DueAt         time.Time       `json:"due_at"`
		Overdue       bool            `json:"overdue"`
	}
	items := []item{}
	for rows.Next() {
		var v item
		var refund []byte
		if err = rows.Scan(&v.ID, &v.Status, &v.Origin, &v.Reason, &v.ReceivedAt, &refund, &v.UserID, &v.OrderID, &v.TransactionID, &v.AmountMinor, &v.Currency, &v.AssignedTo, &v.DueAt, &v.Overdue); err != nil {
			rows.Close()
			unavailable(w)
			return
		}
		v.Refund = json.RawMessage(refund)
		items = append(items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || tx.Commit() != nil {
		unavailable(w)
		return
	}
	next := ""
	if len(items) > 100 {
		items = items[:100]
		last := items[len(items)-1]
		raw, _ := json.Marshal(cursor{At: last.ReceivedAt.UTC(), ID: last.ID})
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Items []item `json:"items"`
		Limit int    `json:"limit"`
		Next  string `json:"next_cursor,omitempty"`
	}{items, 100, next})
}
