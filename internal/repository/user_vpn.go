package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

func (r *userRepo) GetSubscriptionURL(ctx context.Context, userID uuid.UUID) (string, error) {
	var subURL sql.NullString
	err := r.db.QueryRowContext(ctx, "SELECT subscription_url FROM users WHERE id = $1", userID).Scan(&subURL)
	if err != nil {
		return "", err
	}
	return subURL.String, nil
}

func (r *userRepo) GetExpireTime(ctx context.Context, userID uuid.UUID) (time.Time, error) {
	var expireAt sql.NullTime
	err := r.db.QueryRowContext(ctx, "SELECT expire_at FROM users WHERE id = $1", userID).Scan(&expireAt)
	if err != nil {
		return time.Time{}, err
	}
	return expireAt.Time, nil
}

func (r *userRepo) GetVPNSyncInfo(ctx context.Context, userID uuid.UUID) (string, int, error) {
	var vpnName sql.NullString
	var devicesCount int
	err := r.db.QueryRowContext(ctx, "SELECT vpn_username, COALESCE(devices_count, 0) FROM users WHERE id = $1", userID).
		Scan(&vpnName, &devicesCount)
	return vpnName.String, devicesCount, err
}

func (r *userRepo) GetVPNAddDaysInfo(ctx context.Context, userID uuid.UUID) (string, string, string, sql.NullTime, int, error) {
	var tgName, vpnName, subURL sql.NullString
	var currentExpire sql.NullTime
	var devicesCount int
	err := r.db.QueryRowContext(ctx, "SELECT tg_username, vpn_username, expire_at, subscription_url, COALESCE(devices_count, 0) FROM users WHERE id = $1", userID).
		Scan(&tgName, &vpnName, &currentExpire, &subURL, &devicesCount)
	return tgName.String, vpnName.String, subURL.String, currentExpire, devicesCount, err
}

func (r *userRepo) UpdateExpireAt(ctx context.Context, userID uuid.UUID, expireTime time.Time) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET expire_at = $1 WHERE id = $2", expireTime, userID)
	return err
}

func (r *userRepo) UpsertVPNUser(ctx context.Context, userID uuid.UUID, vpnName, subURL string, expireTime time.Time) error {
	query := `
		UPDATE users SET
			vpn_username = $2,
			subscription_url = $3,
			expire_at = GREATEST(expire_at, $4)
		WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, userID, vpnName, subURL, expireTime)
	return err
}
