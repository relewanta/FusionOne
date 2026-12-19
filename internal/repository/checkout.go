package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"time"
)

var ErrSupportUploadQuota = fmt.Errorf("support upload daily quota exceeded")

type CheckoutAttempt struct {
	ID            uuid.UUID
	Target        string
	Amount        float64
	TransactionID string
	PayURL        string
	State         string
}

func (r *Repository) OpenCheckout(ctx context.Context, user uuid.UUID) (*CheckoutAttempt, error) {
	a := &CheckoutAttempt{}
	// Age and legacy local "expired" labels are not provider no-charge proof.
	err := r.db.QueryRowContext(ctx, `SELECT c.id,c.target,c.amount,c.transaction_id,c.pay_url,c.state FROM checkout_attempts c LEFT JOIN payments p ON p.transaction_id=c.transaction_id WHERE c.user_id=$1 AND (c.state IN ('creating','unknown') OR (c.state='ready' AND p.status IN ('pending','expired'))) ORDER BY c.created_at DESC LIMIT 1`, user).Scan(&a.ID, &a.Target, &a.Amount, &a.TransactionID, &a.PayURL, &a.State)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return a, err
}
func (r *Repository) StartCheckout(ctx context.Context, user uuid.UUID, target string, amount float64, provider string, snapshot any) (uuid.UUID, error) {
	id := uuid.New()
	data, err := json.Marshal(snapshot)
	if err != nil {
		return id, err
	}
	if tariff, ok := snapshot.(*Tariff); ok {
		return r.startSubscriptionCheckout(ctx, user, target, amount, provider, tariff, data)
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO checkout_attempts(id,user_id,target,amount,provider_id,request_snapshot) VALUES($1,$2,$3,$4,$5,$6)`, id, user, target, amount, provider, string(data))
	return id, err
}
func (r *Repository) FinishCheckout(ctx context.Context, id uuid.UUID, txID, payURL string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE checkout_attempts SET state='ready',transaction_id=$2,pay_url=$3 WHERE id=$1`, id, txID, payURL)
	return err
}
func (r *Repository) CheckoutUnknown(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE checkout_attempts SET state='unknown' WHERE id=$1`, id)
	return err
}
func (r *Repository) QueueAutomation(ctx context.Context, rule int, user uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO automation_pending(rule_id,user_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, rule, user)
	return err
}

func (r *Repository) CreateDevicePayment(ctx context.Context, tx string, user uuid.UUID, price float64, provider string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO payments(transaction_id,user_id,amount,target_tariff,status,created_at,provider_id) VALUES($1,$2,$3,'buy_device','pending',NOW(),$4)`, tx, user, price, provider)
	return err
}

type PaymentHistoryEntry struct {
	ID        string     `json:"id"`
	Amount    float64    `json:"amount"`
	Status    string     `json:"status"`
	Target    string     `json:"target"`
	PayURL    string     `json:"pay_url,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	PaidAt    *time.Time `json:"paid_at"`
}

func (r *Repository) PaymentHistory(ctx context.Context, user uuid.UUID) ([]PaymentHistoryEntry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT p.transaction_id,p.amount,p.status,COALESCE(p.target_tariff,''),p.created_at,p.paid_at,COALESCE(c.pay_url,'') FROM payments p LEFT JOIN checkout_attempts c ON c.transaction_id=p.transaction_id AND c.user_id=p.user_id WHERE p.user_id=$1 ORDER BY p.created_at DESC,p.transaction_id DESC LIMIT 50`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []PaymentHistoryEntry{}
	for rows.Next() {
		var p PaymentHistoryEntry
		if err := rows.Scan(&p.ID, &p.Amount, &p.Status, &p.Target, &p.CreatedAt, &p.PaidAt, &p.PayURL); err != nil {
			return nil, err
		}
		entries = append(entries, p)
	}
	return entries, rows.Err()
}
func (r *Repository) RotateSubscription(ctx context.Context, user uuid.UUID, token string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		if _, err := tx.db.ExecContext(ctx, `DELETE FROM subscription_aliases WHERE user_id=$1`, user); err != nil {
			return err
		}
		_, err := tx.db.ExecContext(ctx, `INSERT INTO combined_subscriptions(user_id,token) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET token=EXCLUDED.token`, user, token)
		return err
	})
}

func (r *Repository) ReserveSupportUpload(ctx context.Context, user uuid.UUID, bytes, limit int64) error {
	return r.ReserveSupportUploadAt(ctx, user, bytes, limit, time.Now())
}

func (r *Repository) ReserveSupportUploadAt(ctx context.Context, user uuid.UUID, bytes, limit int64, now time.Time) error {
	if user == uuid.Nil || bytes < 0 || limit <= 0 || bytes > limit || now.IsZero() {
		return ErrSupportUploadQuota
	}
	// Pin parameter types before PostgreSQL resolves the SELECT/WHERE expressions.
	// Otherwise $2 may be inferred as text before the BIGINT target is considered.
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO support_upload_usage(user_id,bytes,day)
		SELECT $1::uuid,$2::bigint,$4::date WHERE $2::bigint <= $3::bigint
		ON CONFLICT(user_id,day) DO UPDATE
		SET bytes=support_upload_usage.bytes+EXCLUDED.bytes
		WHERE support_upload_usage.bytes <= $3::bigint-EXCLUDED.bytes
	`, user, bytes, limit, now.UTC().Format("2006-01-02"))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrSupportUploadQuota
	}
	return nil
}

func (r *Repository) AbandonCheckout(ctx context.Context, user uuid.UUID, transactionID string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		p, err := tx.Payment.GetByTransactionIDForUpdate(ctx, transactionID)
		if err != nil {
			return err
		}
		if p.UserID != user {
			return fmt.Errorf("счёт не найден")
		}
		if p.Status != "pending" && p.Status != "failed" && p.Status != "expired" {
			return fmt.Errorf("счёт уже оплачен или активируется; дождитесь результата")
		}
		_, err = tx.db.ExecContext(ctx, `UPDATE checkout_attempts SET state='abandoned' WHERE user_id=$1 AND transaction_id=$2`, user, transactionID)
		return err
	})
}
