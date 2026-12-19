package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type Payment struct {
	TransactionID string
	UserID        uuid.UUID
	Amount        float64
	Status        string
	TargetTariff  string
	CreatedAt     time.Time
	OrderSnapshot *Tariff
}

type PaymentRepository interface {
	GetByTransactionID(ctx context.Context, txID string) (*Payment, error)
	GetByTransactionIDForUpdate(ctx context.Context, txID string) (*Payment, error)
	GetStuckPayments(ctx context.Context, olderThan time.Duration) ([]Payment, error)
	MarkPaid(ctx context.Context, txID string) (bool, error)
	UpdateStatus(ctx context.Context, txID string, status string) error
	MarkFulfilled(ctx context.Context, txID string) error
	MarkFailed(ctx context.Context, txID string) error
}

type paymentRepo struct {
	db DBTX
}

type PendingPaymentCheck struct{ TransactionID, ProviderID string }

// Claim a bounded, fair batch. Updating last_checked_at atomically avoids
// checking the same batch in overlapping jobs or starving newer invoices.
func (r *Repository) PendingPaymentChecks(ctx context.Context, limit int) ([]PendingPaymentCheck, error) {
	// Platega's server TTL is unknown. Keep reconciling known IDs, including
	// invoices previously labelled expired by our local seven-day timer.
	rows, err := r.db.QueryContext(ctx, `WITH candidates AS (
 SELECT transaction_id FROM payments
 WHERE status IN ('pending','expired') AND created_at<NOW()-INTERVAL '1 minute'
 AND (last_checked_at IS NULL OR last_checked_at<NOW()-INTERVAL '1 minute')
 ORDER BY last_checked_at ASC NULLS FIRST,created_at ASC LIMIT $1 FOR UPDATE SKIP LOCKED
 ) UPDATE payments p SET last_checked_at=NOW() FROM candidates c
 WHERE p.transaction_id=c.transaction_id RETURNING p.transaction_id,p.provider_id`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checks := []PendingPaymentCheck{}
	for rows.Next() {
		var p PendingPaymentCheck
		if err = rows.Scan(&p.TransactionID, &p.ProviderID); err != nil {
			return nil, err
		}
		checks = append(checks, p)
	}
	return checks, rows.Err()
}

func (r *paymentRepo) GetByTransactionID(ctx context.Context, txID string) (*Payment, error) {
	return scanPayment(r.db.QueryRowContext(ctx, `SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1`, txID))
}

// SEC-16: Добавлен метод для блокировки строки от конкурентных Webhook запросов
func (r *paymentRepo) GetByTransactionIDForUpdate(ctx context.Context, txID string) (*Payment, error) {
	return scanPayment(r.db.QueryRowContext(ctx, `SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1 FOR UPDATE`, txID))
}

func scanPayment(row *sql.Row) (*Payment, error) {
	p := &Payment{}
	var targetTariff sql.NullString
	var snapshot []byte
	err := row.Scan(&p.TransactionID, &p.UserID, &p.Amount, &p.Status, &targetTariff, &p.CreatedAt, &snapshot)
	if err != nil {
		return nil, err
	}
	p.TargetTariff = targetTariff.String
	if len(snapshot) > 0 {
		if err := json.Unmarshal(snapshot, &p.OrderSnapshot); err != nil {
			return nil, fmt.Errorf("decode payment snapshot: %w", err)
		}
	}
	return p, nil
}

// CreatePaymentSnapshot freezes the tariff purchased by this invoice.
func (r *Repository) CreatePaymentSnapshot(ctx context.Context, txID string, userID uuid.UUID, amount float64, targetTariff string, tariff *Tariff, provider string) error {
	if tariff == nil || tariff.ID == uuid.Nil || tariff.DurationDays <= 0 {
		return fmt.Errorf("invalid payment tariff snapshot")
	}
	snapshot, err := json.Marshal(tariff)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO payments (transaction_id, user_id, amount, target_tariff, status, created_at, order_snapshot, provider_id) VALUES ($1, $2, $3, $4, 'pending', $5, $6, $7)`,
		txID, userID, amount, targetTariff, time.Now().UTC(), string(snapshot), provider,
	)
	return err
}

func (r *paymentRepo) GetStuckPayments(ctx context.Context, olderThan time.Duration) ([]Payment, error) {
	query := `SELECT transaction_id, user_id, amount, status, target_tariff, created_at FROM payments WHERE status IN ('paid', 'provisioning') AND created_at < $1`
	rows, err := r.db.QueryContext(ctx, query, time.Now().UTC().Add(-olderThan))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Payment
	for rows.Next() {
		var p Payment
		var targetTariff sql.NullString
		if err := rows.Scan(&p.TransactionID, &p.UserID, &p.Amount, &p.Status, &targetTariff, &p.CreatedAt); err == nil {
			p.TargetTariff = targetTariff.String
			list = append(list, p)
		}
	}
	return list, rows.Err()
}

func (r *paymentRepo) MarkPaid(ctx context.Context, txID string) (bool, error) {
	res, err := r.db.ExecContext(ctx, "UPDATE payments SET status = 'paid', paid_at = COALESCE(paid_at,NOW()) WHERE transaction_id = $1 AND status IN ('pending','failed','expired')", txID)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func (r *paymentRepo) UpdateStatus(ctx context.Context, txID string, status string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE payments SET status = $1 WHERE transaction_id = $2", status, txID)
	return err
}

func (r *paymentRepo) MarkFulfilled(ctx context.Context, txID string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE payments SET status = 'fulfilled' WHERE transaction_id = $1 AND status IN ('paid', 'provisioning')", txID)
	return err
}

func (r *paymentRepo) MarkFailed(ctx context.Context, txID string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE payments SET status = 'failed' WHERE transaction_id = $1 AND status='pending'", txID)
	return err
}

func (r *Repository) PaymentProvider(ctx context.Context, txID string) (string, error) {
	var provider string
	err := r.db.QueryRowContext(ctx, `SELECT provider_id FROM payments WHERE transaction_id=$1`, txID).Scan(&provider)
	return provider, err
}
