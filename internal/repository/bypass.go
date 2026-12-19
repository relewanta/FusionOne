package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const MaxBypassBytes int64 = 1000000000000000

type BypassConfig struct {
	Enabled  bool        `json:"enabled"`
	SquadIDs []uuid.UUID `json:"squad_ids"`
}
type BypassPackage struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	TrafficBytes int64     `json:"traffic_bytes"`
	Price        float64   `json:"price"`
	IsActive     bool      `json:"is_active"`
}

func (p BypassPackage) Validate() error {
	if p.ID == uuid.Nil || strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 100 || p.TrafficBytes <= 0 || p.TrafficBytes > MaxBypassBytes || math.IsNaN(p.Price) || math.IsInf(p.Price, 0) || p.Price < 0 || p.Price > 1000000000 || math.Abs(p.Price*100-math.Round(p.Price*100)) > 0.00001 || (p.IsActive && p.Price <= 0) {
		return fmt.Errorf("укажите название, объём и положительную цену активного пакета")
	}
	return nil
}

type BypassAccount struct {
	ObservedBytes  int64
	UserID         uuid.UUID
	VPNUsername    string
	ShortUUID      string
	PurchasedBytes int64
	UsedBytes      int64
	Provisioned    bool
	SyncedAt       sql.NullTime
	Dirty          bool
}
type BypassRepository struct{ db DBTX }

func (r *BypassRepository) Config(ctx context.Context) (BypassConfig, error) {
	c := BypassConfig{SquadIDs: []uuid.UUID{}}
	var raw []byte
	err := r.db.QueryRowContext(ctx, "SELECT enabled,squad_ids FROM bypass_config WHERE id=TRUE").Scan(&c.Enabled, &raw)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c.SquadIDs)
	return c, err
}
func (r *BypassRepository) SaveConfig(ctx context.Context, c BypassConfig) error {
	if c.SquadIDs == nil {
		c.SquadIDs = []uuid.UUID{}
	}
	raw, err := json.Marshal(c.SquadIDs)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE bypass_config SET enabled=$1,squad_ids=$2 WHERE id=TRUE", c.Enabled, string(raw))
	return err
}
func (r *BypassRepository) Packages(ctx context.Context, activeOnly bool) ([]BypassPackage, error) {
	q := "SELECT id,name,traffic_bytes,price,is_active FROM bypass_packages"
	if activeOnly {
		q += " WHERE is_active=TRUE AND price>0"
	}
	q += " ORDER BY traffic_bytes,id"
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BypassPackage{}
	for rows.Next() {
		var p BypassPackage
		if err = rows.Scan(&p.ID, &p.Name, &p.TrafficBytes, &p.Price, &p.IsActive); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (r *BypassRepository) Package(ctx context.Context, id uuid.UUID) (*BypassPackage, error) {
	p := &BypassPackage{}
	err := r.db.QueryRowContext(ctx, "SELECT id,name,traffic_bytes,price,is_active FROM bypass_packages WHERE id=$1", id).Scan(&p.ID, &p.Name, &p.TrafficBytes, &p.Price, &p.IsActive)
	return p, err
}
func (r *BypassRepository) PackageForUpdate(ctx context.Context, id uuid.UUID) (*BypassPackage, error) {
	p := &BypassPackage{}
	err := r.db.QueryRowContext(ctx, "SELECT id,name,traffic_bytes,price,is_active FROM bypass_packages WHERE id=$1 FOR UPDATE", id).Scan(&p.ID, &p.Name, &p.TrafficBytes, &p.Price, &p.IsActive)
	return p, err
}
func (r *BypassRepository) CreatePackage(ctx context.Context, p BypassPackage) error {
	var id uuid.UUID
	return r.db.QueryRowContext(ctx, `INSERT INTO bypass_packages(id,name,traffic_bytes,price,is_active) VALUES($1,$2,$3,$4,$5) ON CONFLICT(id) DO NOTHING RETURNING id`, p.ID, p.Name, p.TrafficBytes, p.Price, p.IsActive).Scan(&id)
}
func (r *BypassRepository) SavePackage(ctx context.Context, p BypassPackage) error {
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO bypass_packages(id,name,traffic_bytes,price,is_active) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,traffic_bytes=excluded.traffic_bytes,price=excluded.price,is_active=excluded.is_active`, p.ID, p.Name, p.TrafficBytes, p.Price, p.IsActive)
	return err
}
func (r *BypassRepository) EnsureAccount(ctx context.Context, id uuid.UUID, shortUUID string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO bypass_accounts(user_id,vpn_username,short_uuid) VALUES($1,$2,$3) ON CONFLICT(user_id) DO NOTHING`, id, "bp_"+strings.ReplaceAll(id.String(), "-", ""), shortUUID)
	return err
}
func (r *BypassRepository) Account(ctx context.Context, id uuid.UUID, lock bool) (*BypassAccount, error) {
	q := "SELECT user_id,vpn_username,short_uuid,purchased_bytes,used_bytes,provisioned,synced_at,dirty,observed_bytes FROM bypass_accounts WHERE user_id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	a := &BypassAccount{}
	err := r.db.QueryRowContext(ctx, q, id).Scan(&a.UserID, &a.VPNUsername, &a.ShortUUID, &a.PurchasedBytes, &a.UsedBytes, &a.Provisioned, &a.SyncedAt, &a.Dirty, &a.ObservedBytes)
	return a, err
}
func (r *BypassRepository) MarkAllDirty(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, "UPDATE bypass_accounts SET dirty=TRUE")
	return err
}

// AccountsDueForSync returns a page of live/changed accounts. Marking attempts
// before I/O prevents a failing account from starving subsequent pages.
func (r *BypassRepository) AccountsDueForSync(ctx context.Context, before time.Time, limit int) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT a.user_id FROM bypass_accounts a JOIN users u ON u.id=a.user_id
 WHERE (a.dirty OR (a.purchased_bytes > a.used_bytes AND u.is_active AND u.expire_at > NOW()))
 AND (a.sync_attempted_at IS NULL OR a.sync_attempted_at < $1)
 ORDER BY a.dirty DESC, a.sync_attempted_at ASC NULLS FIRST, a.user_id LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Grant is called inside the payment transaction. The immutable invoice determines bytes.
func (r *BypassRepository) Grant(ctx context.Context, txID string, id uuid.UUID, bytes int64) error {
	if bytes <= 0 || bytes > MaxBypassBytes {
		return fmt.Errorf("invalid traffic grant")
	}
	result, err := r.db.ExecContext(ctx, "INSERT INTO bypass_grants(transaction_id,user_id,traffic_bytes) VALUES($1,$2,$3) ON CONFLICT(transaction_id) DO NOTHING", txID, id, bytes)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE bypass_accounts SET purchased_bytes=purchased_bytes+$2,dirty=TRUE WHERE user_id=$1", id, bytes)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE bypass_exhaustion_notifications SET cancelled_at=NOW()
 WHERE user_id=$1 AND sent_at IS NULL AND cancelled_at IS NULL`, id)
	return err
}
func (r *BypassRepository) CreateInvoice(ctx context.Context, txID string, id uuid.UUID, p BypassPackage, provider string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO payments(transaction_id,user_id,amount,target_tariff,status,created_at,provider_id,traffic_bytes)
 VALUES($1,$2,$3,$4,'pending',$5,$6,$7)`, txID, id, p.Price, "bypass:"+p.ID.String(), time.Now().UTC(), provider, p.TrafficBytes)
	return err
}
func (r *BypassRepository) InvoiceBytes(ctx context.Context, txID string) (int64, error) {
	var n int64
	err := r.db.QueryRowContext(ctx, "SELECT traffic_bytes FROM payments WHERE transaction_id=$1", txID).Scan(&n)
	return n, err
}
func (r *BypassRepository) EnsureSubscriptionToken(ctx context.Context, id uuid.UUID, token string) (string, error) {
	var out string
	err := r.db.QueryRowContext(ctx, `INSERT INTO combined_subscriptions(user_id,token) VALUES($1,$2)
 ON CONFLICT(user_id) DO UPDATE SET user_id=excluded.user_id RETURNING token`, id, token).Scan(&out)
	return out, err
}
func (r *BypassRepository) SubscriptionOwner(ctx context.Context, token string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, "SELECT user_id FROM combined_subscriptions WHERE token=$1 UNION ALL SELECT user_id FROM subscription_aliases WHERE token=$1 LIMIT 1", token).Scan(&id)
	return id, err
}

func (r *BypassRepository) SubscriptionToken(ctx context.Context, id uuid.UUID) (string, error) {
	var token string
	err := r.db.QueryRowContext(ctx, "SELECT token FROM combined_subscriptions WHERE user_id=$1", id).Scan(&token)
	return token, err
}

func (r *BypassRepository) MarkSyncAttempt(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "UPDATE bypass_accounts SET sync_attempted_at=NOW() WHERE user_id=$1", id)
	return err
}

func (r *BypassRepository) MarkDirty(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "UPDATE bypass_accounts SET dirty=TRUE WHERE user_id=$1", id)
	return err
}

// QueueExhaustion runs in the same transaction as the confirmed quota projection.
func (r *BypassRepository) QueueExhaustion(ctx context.Context, id uuid.UUID, quota int64) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO bypass_exhaustion_notifications(user_id,quota_bytes) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, quota)
	return err
}

// ClaimExhaustion must run inside WithTx. Row locks serialize delivery across replicas.
func (r *BypassRepository) ClaimExhaustion(ctx context.Context) (uuid.UUID, int64, error) {
	var id uuid.UUID
	var quota int64
	err := r.db.QueryRowContext(ctx, `SELECT user_id,quota_bytes FROM bypass_exhaustion_notifications
 WHERE sent_at IS NULL AND cancelled_at IS NULL AND next_attempt_at <= NOW()
 ORDER BY next_attempt_at,created_at,user_id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &quota)
	return id, quota, err
}
func (r *BypassRepository) FinishExhaustion(ctx context.Context, id uuid.UUID, quota int64, delivered bool) error {
	_, err := r.db.ExecContext(ctx, `UPDATE bypass_exhaustion_notifications
 SET attempts=attempts+1,sent_at=CASE WHEN $3 THEN NOW() ELSE sent_at END,
 next_attempt_at=NOW()+INTERVAL '1 minute' WHERE user_id=$1 AND quota_bytes=$2`, id, quota, delivered)
	return err
}
func (r *BypassRepository) CancelExhaustion(ctx context.Context, id uuid.UUID, quota int64) error {
	_, err := r.db.ExecContext(ctx, `UPDATE bypass_exhaustion_notifications SET cancelled_at=NOW() WHERE user_id=$1 AND quota_bytes=$2`, id, quota)
	return err
}

var ErrBypassProjectionChanged = errors.New("обходной баланс изменился во время синхронизации; повтор необходим")

func (r *BypassRepository) Generation(ctx context.Context, id uuid.UUID) (int64, error) {
	var v int64
	err := r.db.QueryRowContext(ctx, `SELECT generation FROM bypass_accounts WHERE user_id=$1`, id).Scan(&v)
	return v, err
}
func (r *BypassRepository) SaveSyncVersion(ctx context.Context, id uuid.UUID, used, observed int64, applied bool, generation int64) error {
	result, err := r.db.ExecContext(ctx, `UPDATE bypass_accounts SET used_bytes=GREATEST(used_bytes,$2),observed_bytes=GREATEST(observed_bytes,$3),provisioned=TRUE,synced_at=NOW(),dirty=NOT $4 WHERE user_id=$1 AND generation=$5`, id, used, observed, applied, generation)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrBypassProjectionChanged
	}
	return nil
}
