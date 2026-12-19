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
	rows, err := tx.QueryContext(r.Context(), `SELECT i.id,i.status,i.origin,COALESCE(i.safe_error,''),i.received_at,i.binding->'refund_observation',COALESCE(a.user_id::text,''),COALESCE(a.order_id::text,''),i.external_tx,i.amount_minor,i.currency FROM payment_inbox i LEFT JOIN payment_attempts a ON a.provider=i.provider AND a.merchant=i.merchant AND a.external_tx=i.external_tx WHERE i.state='resolution_required' AND ($1::timestamptz IS NULL OR (i.received_at,i.id)<($1::timestamptz,$2::uuid)) ORDER BY i.received_at DESC,i.id DESC LIMIT 101`, before, beforeID)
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
	}
	items := []item{}
	for rows.Next() {
		var v item
		var refund []byte
		if err = rows.Scan(&v.ID, &v.Status, &v.Origin, &v.Reason, &v.ReceivedAt, &refund, &v.UserID, &v.OrderID, &v.TransactionID, &v.AmountMinor, &v.Currency); err != nil {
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
