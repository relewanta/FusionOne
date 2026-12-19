package v1candidate

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
)

// Claim is a workflow hint. Other current support staff may still read/reply;
// only the assignee or an owner may release an existing assignment.
func (s *SupportStore) ClaimTicket(ctx context.Context, ticket string, release bool) error {
	tx, err := s.staffTicket(ctx, ticket)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	var assigned sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT state,assigned_admin_id FROM support_tickets WHERE id=$1 FOR UPDATE`, ticket).Scan(&state, &assigned); err != nil {
		return err
	}
	if state != "open" {
		return ErrSupportConflict
	}
	p := actor.FromContext(ctx)
	staffID, _ := strconv.ParseInt(p.ID, 10, 64) // principal was validated by staffTicket.
	var next any = staffID
	if release {
		if (!assigned.Valid || assigned.Int64 != staffID) && p.Role != "admin" {
			return ErrSupportConflict
		}
		if !assigned.Valid {
			return tx.Commit()
		}
		next = nil
	} else if assigned.Valid {
		if assigned.Int64 != staffID {
			return ErrSupportConflict
		}
		return tx.Commit()
	}
	now := s.now().UTC()
	if now.IsZero() {
		return ErrSupportUnavailable
	}
	var revision int64
	if err = tx.QueryRowContext(ctx, `UPDATE support_tickets SET assigned_admin_id=$2,revision=revision+1 WHERE id=$1 RETURNING revision`, ticket, next).Scan(&revision); err != nil {
		return err
	}
	var before any
	if assigned.Valid {
		before = assigned.Int64
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'staff_support_assignment','support_assignment',jsonb_build_object('ticket_id',$3::text,'before_assigned_admin_id',$4::bigint,'assigned_admin_id',$5::bigint,'revision',$6::bigint),$7)`, uuid.NewString(), p.ID, ticket, before, next, revision, now)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrSupportUnavailable
	}
	return tx.Commit()
}
