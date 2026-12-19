package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"remnawave-fusion/internal/domain/actor"
	"strconv"
)

var ErrStaffSecurityAction = errors.New("invalid security action")

type StaffSecurityState struct {
	Enabled  bool   `json:"mfa_enabled"`
	Revision string `json:"revision"`
}

func (r *Repository) StaffSecuritySnapshot(ctx context.Context, id int) (StaffSecurityState, error) {
	var state StaffSecurityState
	var stamp int64
	err := r.db.QueryRowContext(ctx, `SELECT a.owner_revision,COALESCE(m.enabled,FALSE) FROM admin_users a LEFT JOIN admin_mfa m ON m.admin_id=a.id WHERE a.id=$1`, id).Scan(&stamp, &state.Enabled)
	if err != nil {
		return state, err
	}
	if stamp <= 0 {
		return state, fmt.Errorf("security revision unavailable")
	}
	raw, _ := json.Marshal([]any{id, state.Enabled})
	digest := sha256.Sum256(raw)
	state.Revision = "v1:" + strconv.FormatInt(stamp, 10) + ":" + hex.EncodeToString(digest[:])
	return state, nil
}

// Authenticate is deliberately before the mutation savepoint: a successfully
// consumed OTP remains consumed if subsequent command validation/audit fails,
// preserving the existing anti-replay behavior. No credential values reach audit.
func (r *Repository) StaffSecurityCommand(ctx context.Context, id int, expected, action string, authenticate, apply func(*Repository) error) (StaffSecurityState, error) {
	var state StaffSecurityState
	var commandErr error
	if expected == "" {
		return state, ErrOwnerOperationConflict
	}
	fields := map[string][]string{"setup_mfa": {"mfa_enrollment"}, "enable_mfa": {"mfa_enabled"}, "disable_mfa": {"mfa_enrollment", "mfa_enabled"}, "password": {"credentials", "sessions"}, "revoke_all": {"sessions"}}
	changed, ok := fields[action]
	if !ok {
		return state, ErrStaffSecurityAction
	}
	err := r.WithTx(ctx, func(tx *Repository) error {
		p := actor.FromContext(ctx)
		if p.Channel != actor.HTTP || p.ID != strconv.Itoa(id) || p.Authorize(actor.Support, "") != nil {
			return actor.ErrForbidden
		}
		var locked int
		e := tx.db.QueryRowContext(ctx, `SELECT id FROM admin_users WHERE id=$1 AND role IN ('admin','moderator') FOR UPDATE`, id).Scan(&locked)
		if e == sql.ErrNoRows {
			return actor.ErrForbidden
		}
		if e != nil {
			return e
		}
		if e = tx.checkOwnerSession(ctx, p); e != nil {
			return e
		}
		before, e := tx.StaffSecuritySnapshot(ctx, id)
		if e != nil {
			return e
		}
		if expected != before.Revision {
			return ErrOwnerOperationConflict
		}
		if e = authenticate(tx); e != nil {
			return e
		}
		if _, e = tx.db.ExecContext(ctx, "SAVEPOINT staff_security_change"); e != nil {
			return e
		}
		commandErr = apply(tx)
		if commandErr == nil {
			// Includes revoke-all and idempotent disable: every accepted command advances
			// the private configuration stamp, never the public credential content hash.
			_, commandErr = tx.db.ExecContext(ctx, `UPDATE admin_users SET owner_revision=owner_revision WHERE id=$1`, id)
		}
		if commandErr == nil {
			state, commandErr = tx.StaffSecuritySnapshot(ctx, id)
		}
		if commandErr == nil {
			oldStamp, _ := ownerAuditVersion(before.Revision)
			newStamp, _ := ownerAuditVersion(state.Revision)
			raw, _ := json.Marshal(changed)
			_, commandErr = tx.db.ExecContext(ctx, `INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields) VALUES($1,'staff_security',$2,'update',$3,$4,$5,$6::jsonb)`, id, strconv.Itoa(id), "security_"+action, oldStamp, newStamp, string(raw))
		}
		if commandErr != nil {
			if _, e = tx.db.ExecContext(ctx, "ROLLBACK TO SAVEPOINT staff_security_change"); e != nil {
				return e
			}
		}
		_, e = tx.db.ExecContext(ctx, "RELEASE SAVEPOINT staff_security_change")
		return e
	})
	if err != nil {
		return StaffSecurityState{}, err
	}
	if commandErr != nil {
		return StaffSecurityState{}, commandErr
	}
	return state, nil
}
