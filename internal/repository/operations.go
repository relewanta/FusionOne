package repository

import (
	"context"
	"time"
)

// Read models keep operational diagnostics typed without exposing SQL to HTTP.
type OperationsSummary struct {
	PendingActivations          int               `json:"pending_activations"`
	PendingNotifications        int               `json:"pending_notifications"`
	PendingSupportNotifications int               `json:"pending_support_notifications"`
	PendingVPNSync              int               `json:"pending_vpn_sync"`
	UnknownCheckouts            int               `json:"unknown_checkouts"`
	Orders                      []OperationOrder  `json:"orders"`
	UnknownAttempts             []UnknownCheckout `json:"unknown_attempts"`
}

type OperationOrder struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Amount    float64   `json:"amount"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type UnknownCheckout struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Amount    float64   `json:"amount"`
	Provider  string    `json:"provider"`
	CreatedAt time.Time `json:"created_at"`
}

func (r *Repository) OperationsSummary(ctx context.Context) (*OperationsSummary, error) {
	s := &OperationsSummary{Orders: []OperationOrder{}, UnknownAttempts: []UnknownCheckout{}}
	err := r.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM payments WHERE status IN('paid','provisioning')),
 (SELECT count(*) FROM notification_outbox WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL),
 (SELECT count(*) FROM support_notifications WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL),
 (SELECT count(*) FROM vpn_reconcile),
 (SELECT count(*) FROM checkout_attempts WHERE state IN('creating','unknown'))`).Scan(
		&s.PendingActivations, &s.PendingNotifications, &s.PendingSupportNotifications, &s.PendingVPNSync, &s.UnknownCheckouts)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT transaction_id,user_id,amount,status,created_at FROM payments WHERE status IN('paid','provisioning') ORDER BY created_at LIMIT 30`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var order OperationOrder
		if err = rows.Scan(&order.ID, &order.UserID, &order.Amount, &order.Status, &order.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		s.Orders = append(s.Orders, order)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT id,user_id,amount,provider_id,created_at FROM checkout_attempts WHERE state IN('creating','unknown') ORDER BY created_at LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var attempt UnknownCheckout
		if err := rows.Scan(&attempt.ID, &attempt.UserID, &attempt.Amount, &attempt.Provider, &attempt.CreatedAt); err != nil {
			return nil, err
		}
		s.UnknownAttempts = append(s.UnknownAttempts, attempt)
	}
	return s, rows.Err()
}

type OperationalMetrics struct {
	PaidOrders, Notifications, SupportNotifications, VPNSync int
	OldestPaidOrderSeconds, BypassSyncAgeSeconds             float64
}

func (r *Repository) OperationalMetrics(ctx context.Context) (OperationalMetrics, error) {
	var m OperationalMetrics
	err := r.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM payments WHERE status IN('paid','provisioning')),
 (SELECT count(*) FROM notification_outbox WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL),
 (SELECT count(*) FROM support_notifications WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL),
 (SELECT count(*) FROM vpn_reconcile),
 COALESCE((SELECT EXTRACT(EPOCH FROM NOW()-MIN(created_at)) FROM payments WHERE status IN('paid','provisioning')),0),
 COALESCE((SELECT MAX(EXTRACT(EPOCH FROM NOW()-COALESCE(a.synced_at,u.created_at))) FROM bypass_accounts a JOIN users u ON u.id=a.user_id WHERE a.dirty OR (u.is_active AND u.expire_at>NOW() AND a.purchased_bytes>a.used_bytes)),0)`).Scan(
		&m.PaidOrders, &m.Notifications, &m.SupportNotifications, &m.VPNSync, &m.OldestPaidOrderSeconds, &m.BypassSyncAgeSeconds)
	return m, err
}
