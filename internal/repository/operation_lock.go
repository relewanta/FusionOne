package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"time"
)

// Short SQL leases serialize external projections without holding a connection
// or row transaction during network I/O. Deadline is shorter than lease TTL.
func (r *Repository) WithOperationLock(ctx context.Context, key string, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	owner := uuid.New()
	for {
		var claimed int
		err := r.db.QueryRowContext(ctx, `INSERT INTO operation_leases(key,owner,expires_at) VALUES($1,$2,NOW()+INTERVAL '45 seconds') ON CONFLICT(key) DO UPDATE SET owner=EXCLUDED.owner,expires_at=EXCLUDED.expires_at WHERE operation_leases.expires_at<NOW() RETURNING 1`, key, owner).Scan(&claimed)
		if err == nil {
			break
		}
		if err != sql.ErrNoRows {
			return err
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	defer func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer releaseCancel()
		r.db.ExecContext(releaseCtx, `DELETE FROM operation_leases WHERE key=$1 AND owner=$2`, key, owner)
	}()
	return fn(ctx)
}
func (r *Repository) RestoreExpiry(ctx context.Context, id uuid.UUID, original sql.NullTime, expected time.Time) error {
	res, err := r.db.ExecContext(ctx, `UPDATE users SET expire_at=$1 WHERE id=$2 AND expire_at=$3`, original, id, expected)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("subscription changed concurrently; refusing stale rollback")
	}
	return nil
}
func (r *Repository) RollbackPromoGrant(ctx context.Context, id uuid.UUID, code string, original sql.NullTime, expected time.Time) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		if err := tx.RestoreExpiry(ctx, id, original, expected); err != nil {
			return err
		}
		return tx.Promocode.RollbackUsage(ctx, id, code)
	})
}

func (r *Repository) SetEntitledSquads(ctx context.Context, id uuid.UUID, squads []string) error {
	data, err := json.Marshal(squads)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE users SET entitled_squads=$1 WHERE id=$2`, string(data), id)
	return err
}
func (r *Repository) EntitledSquads(ctx context.Context, id uuid.UUID) ([]string, error) {
	var data []byte
	err := r.db.QueryRowContext(ctx, `SELECT entitled_squads FROM users WHERE id=$1`, id).Scan(&data)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	var squads []string
	err = json.Unmarshal(data, &squads)
	return squads, err
}
