package repository

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
)

type VPNReconcile struct {
	UserID     uuid.UUID
	Generation int64
}

func (r *Repository) ClaimVPNReconcile(ctx context.Context) (*VPNReconcile, error) {
	n := &VPNReconcile{}
	err := r.db.QueryRowContext(ctx, `WITH candidate AS(SELECT user_id FROM vpn_reconcile WHERE next_attempt_at<=NOW() ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE vpn_reconcile v SET next_attempt_at=NOW()+INTERVAL '2 minutes',attempts=attempts+1 FROM candidate c WHERE v.user_id=c.user_id RETURNING v.user_id,v.generation`).Scan(&n.UserID, &n.Generation)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return n, err
}
func (r *Repository) FinishVPNReconcile(ctx context.Context, n *VPNReconcile) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM vpn_reconcile WHERE user_id=$1 AND generation=$2`, n.UserID, n.Generation)
	return err
}
func (r *Repository) ClaimVPNCleanup(ctx context.Context) (string, error) {
	var name string
	err := r.db.QueryRowContext(ctx, `WITH candidate AS(SELECT username FROM vpn_cleanup WHERE next_attempt_at<=NOW() ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE vpn_cleanup v SET next_attempt_at=NOW()+INTERVAL '2 minutes' FROM candidate c WHERE v.username=c.username RETURNING v.username`).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}
func (r *Repository) FinishVPNCleanup(ctx context.Context, name string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM vpn_cleanup WHERE username=$1`, name)
	return err
}
