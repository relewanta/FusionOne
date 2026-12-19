package repository

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
)

var ErrAdminAccessProtected = errors.New("admin account is protected")

func (r *Repository) DeleteAdminProtected(ctx context.Context, actor, target int) error {
	if actor == target {
		return ErrAdminAccessProtected
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		if _, err := tx.lockProtectedAdmin(ctx, actor, target); err != nil {
			return err
		}
		return tx.AdminUser.Delete(ctx, target)
	})
}

// Lock order is shared by owner and legacy entry points; do not nest WithTx.
func (r *Repository) lockProtectedAdmin(ctx context.Context, actor, target int) (*AdminUser, error) {
	if _, ok := r.db.(*sql.Tx); !ok {
		return nil, ErrAdminAccessProtected
	}
	rows, err := r.db.QueryContext(ctx, "SELECT id FROM admin_users WHERE role='admin' ORDER BY id FOR UPDATE")
	if err != nil {
		return nil, err
	}
	count := 0
	actorPresent := false
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		count++
		if id == actor {
			actorPresent = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if !actorPresent {
		return nil, ErrAdminAccessProtected
	}
	var locked int
	if err := r.db.QueryRowContext(ctx, "SELECT id FROM admin_users WHERE id=$1 FOR UPDATE", target).Scan(&locked); err != nil {
		return nil, err
	}
	user, err := r.AdminUser.GetByID(ctx, target)
	if err != nil {
		return nil, err
	}
	if user.Role == "admin" && count <= 1 {
		return nil, ErrAdminAccessProtected
	}

	return user, nil
}

// Conditional writes prevent a stale admin form (or a failed compensation) from
// overwriting a newer renewal/device update made by another actor.
func (r *Repository) CompareUserExpiry(ctx context.Context, id uuid.UUID, value, expected sql.NullTime) (bool, error) {
	result, err := r.db.ExecContext(ctx, "UPDATE users SET expire_at=$1 WHERE id=$2 AND expire_at IS NOT DISTINCT FROM $3", value, id, expected)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
func (r *Repository) CompareUserDevices(ctx context.Context, id uuid.UUID, value, expected int) (bool, error) {
	result, err := r.db.ExecContext(ctx, "UPDATE users SET devices_count=$1 WHERE id=$2 AND devices_count=$3", value, id, expected)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// The key is scoped to admin settings writers and held only for this transaction.
func (r *Repository) LockAdminSettings(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, "SELECT pg_advisory_xact_lock(821379104)")
	return err
}

func (r *Repository) AutomationForUpdate(ctx context.Context, id int) (*AutomationRule, error) {
	rule := &AutomationRule{}
	err := r.db.QueryRowContext(ctx, "SELECT id,name,condition_type,condition_value,action_type,action_value,COALESCE(notification_text,''),is_active FROM automation_rules WHERE id=$1 FOR UPDATE", id).Scan(&rule.ID, &rule.Name, &rule.ConditionType, &rule.ConditionValue, &rule.ActionType, &rule.ActionValue, &rule.NotificationText, &rule.IsActive)
	return rule, err
}
