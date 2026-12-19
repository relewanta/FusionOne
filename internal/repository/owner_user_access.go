package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"time"
)

func userAccessDigest(id uuid.UUID, expiry sql.NullTime, devices int, active bool, tariff uuid.NullUUID) string {
	var end any
	if expiry.Valid {
		end = expiry.Time.UTC()
	}
	var plan any
	if tariff.Valid {
		plan = tariff.UUID.String()
	}
	raw, _ := json.Marshal([]any{id.String(), end, devices, active, plan})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func OwnerUserListRevision(u AdminUserView) (string, error) {
	if u.OwnerRevision <= 0 {
		return "", fmt.Errorf("user revision unavailable")
	}
	return fmt.Sprintf("v1:%d:%s", u.OwnerRevision, userAccessDigest(u.ID, u.ExpireAt, u.Devices, u.IsActive, u.TariffID)), nil
}
func (r *Repository) OwnerUserAccessRevision(ctx context.Context, u *User) (string, error) {
	return r.OwnerRecordRevision(ctx, "user_access", u.ID.String(), userAccessDigest(u.ID, u.ExpireAt, u.DevicesCount, u.IsActive, u.TariffID))
}

// Receipt is trusted server data, never a client-supplied compensation command.
type OwnerUserChange struct {
	BeforeExpiry, AfterExpiry   sql.NullTime
	BeforeDevices, AfterDevices int
	Kind, Revision              string
	OperationID                 uuid.UUID
}

func (r *Repository) lockOwnerUser(ctx context.Context, id uuid.UUID) (*User, error) {
	if _, ok := r.db.(*sql.Tx); !ok {
		return nil, fmt.Errorf("user lock requires transaction")
	}
	var locked uuid.UUID
	if err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&locked); err != nil {
		return nil, err
	}
	return r.User.GetByID(ctx, id)
}
func (r *Repository) ApplyOwnerUserAccess(ctx context.Context, id uuid.UUID, expected, kind string, amount int, now time.Time) (OwnerUserChange, error) {
	var result OwnerUserChange
	if expected == "" {
		return result, ErrOwnerOperationConflict
	}
	if (kind == "days" && (amount == 0 || amount < -3650 || amount > 3650)) || (kind == "devices" && (amount < 1 || amount > MaxTariffDevices)) || (kind != "days" && kind != "devices") {
		return result, fmt.Errorf("invalid user adjustment")
	}
	err := r.WithTx(ctx, func(tx *Repository) error {
		u, err := tx.lockOwnerUser(ctx, id)
		if err != nil {
			return err
		}
		before, err := tx.OwnerUserAccessRevision(ctx, u)
		if err != nil {
			return err
		}
		if before != expected {
			return ErrOwnerOperationConflict
		}
		result = OwnerUserChange{BeforeExpiry: u.ExpireAt, BeforeDevices: u.DevicesCount, Kind: kind, OperationID: uuid.New()}
		field := "devices_count"
		if kind == "days" {
			now = now.UTC()
			end := now.AddDate(0, 0, amount)
			if u.ExpireAt.Valid && ((amount > 0 && u.ExpireAt.Time.After(now)) || amount < 0) {
				end = u.ExpireAt.Time.UTC().AddDate(0, 0, amount)
			}
			_, err = tx.db.ExecContext(ctx, `UPDATE users SET expire_at=$2,owner_revision=0 WHERE id=$1`, id, end)
			field = "expire_at"
		} else {
			_, err = tx.db.ExecContext(ctx, `UPDATE users SET devices_count=$2,owner_revision=0 WHERE id=$1`, id, amount)
		}
		if err != nil {
			return err
		}
		u, err = tx.User.GetByID(ctx, id)
		if err != nil {
			return err
		}
		result.AfterExpiry = u.ExpireAt
		result.AfterDevices = u.DevicesCount
		result.Revision, err = tx.OwnerUserAccessRevision(ctx, u)
		if err != nil {
			return err
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "user_access", SubjectID: id.String(), Action: "update", BeforeRevision: before, AfterRevision: result.Revision, ChangedFields: []string{field}, OperationID: result.OperationID})
	})
	return result, err
}
func (r *Repository) CompensateOwnerUserAccess(ctx context.Context, id uuid.UUID, receipt OwnerUserChange) (bool, error) {
	changed := false
	if receipt.OperationID == uuid.Nil || (receipt.Kind != "days" && receipt.Kind != "devices") {
		return false, fmt.Errorf("invalid compensation receipt")
	}
	err := r.WithTx(ctx, func(tx *Repository) error {
		u, err := tx.lockOwnerUser(ctx, id)
		if err != nil {
			return err
		}
		before, err := tx.OwnerUserAccessRevision(ctx, u)
		if err != nil {
			return err
		}
		if before != receipt.Revision {
			return nil
		}
		field := "devices_count"
		if receipt.Kind == "days" {
			_, err = tx.db.ExecContext(ctx, `UPDATE users SET expire_at=$2,owner_revision=0 WHERE id=$1`, id, receipt.BeforeExpiry)
			field = "expire_at"
		} else {
			_, err = tx.db.ExecContext(ctx, `UPDATE users SET devices_count=$2,owner_revision=0 WHERE id=$1`, id, receipt.BeforeDevices)
		}
		if err != nil {
			return err
		}
		u, err = tx.User.GetByID(ctx, id)
		if err != nil {
			return err
		}
		after, err := tx.OwnerUserAccessRevision(ctx, u)
		if err != nil {
			return err
		}
		err = tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "user_access", SubjectID: id.String(), Action: "update", ReasonCode: "owner_compensate", BeforeRevision: before, AfterRevision: after, ChangedFields: []string{field}, OperationID: receipt.OperationID})
		if err == nil {
			changed = true
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}
