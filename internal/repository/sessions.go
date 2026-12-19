package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"time"
)

func sessionHash(token string) string {
	v := sha256.Sum256([]byte(token))
	return hex.EncodeToString(v[:])
}
func (r *Repository) RevokeSession(ctx context.Context, token string, expires time.Time) error {
	// Serialize a late authorization check with creation of a token tombstone.
	apply := func(tx *Repository) error {
		if _, err := tx.db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:session:'||$1,0))`, sessionHash(token)); err != nil {
			return err
		}
		_, err := tx.db.ExecContext(ctx, `INSERT INTO revoked_sessions(token_hash,expires_at) VALUES($1,$2) ON CONFLICT DO NOTHING`, sessionHash(token), expires)
		return err
	}
	if _, ok := r.db.(*sql.Tx); ok {
		return apply(r)
	}
	return r.WithTx(ctx, apply)
}
func (r *Repository) SessionRevoked(ctx context.Context, token, kind, subject string, issued time.Time) (bool, error) {
	var revoked bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$1 AND expires_at>NOW()) OR EXISTS(SELECT 1 FROM session_barriers WHERE kind=$2 AND subject=$3 AND not_before>=$4)`, sessionHash(token), kind, subject, issued).Scan(&revoked)
	return revoked, err
}
func (r *Repository) RevokeAllSessions(ctx context.Context, kind, subject string) error {
	return r.RevokeAllSessionsAt(ctx, kind, subject, time.Time{})
}

// RevokeAllSessionsAt takes only a trusted service clock. Database wall-clock and
// the existing barrier are floors; clock correction can never lower the cutoff.
func (r *Repository) RevokeAllSessionsAt(ctx context.Context, kind, subject string, at time.Time) error {
	apply := func(tx *Repository) error {
		if kind == "admin" {
			var id int
			err := tx.db.QueryRowContext(ctx, `SELECT id FROM admin_users WHERE id=$1 FOR UPDATE`, subject).Scan(&id)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
		}
		// Wall-clock at the statement, not transaction start; barriers never move
		// backwards when a server clock is corrected or revokes are reordered.
		var floor any
		if !at.IsZero() {
			floor = at.UTC()
		}
		_, err := tx.db.ExecContext(ctx, `INSERT INTO session_barriers(kind,subject,not_before) VALUES($1,$2,GREATEST(clock_timestamp(),$3::timestamptz)) ON CONFLICT(kind,subject) DO UPDATE SET not_before=GREATEST(session_barriers.not_before,EXCLUDED.not_before)`, kind, subject, floor)
		return err
	}
	if _, ok := r.db.(*sql.Tx); ok {
		return apply(r)
	}
	return r.WithTx(ctx, apply)
}

func (r *Repository) MaintainEphemeralState(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM revoked_sessions WHERE expires_at<NOW(); DELETE FROM operation_leases WHERE expires_at<NOW()-INTERVAL '1 hour'; DELETE FROM support_upload_usage WHERE day<(NOW() AT TIME ZONE 'UTC')::date-14; DELETE FROM support_ingress_usage WHERE day<(NOW() AT TIME ZONE 'UTC')::date-14`)
	return err
}

// SessionRevokedAt is used by the MiniApp exchange's controlled server clock;
// it does not extend a family or erase the account's durable revoke barrier.
func (r *Repository) SessionRevokedAt(ctx context.Context, token, kind, subject string, issued, now time.Time) (bool, error) {
	var revoked bool
	e := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$1 AND expires_at>$5) OR EXISTS(SELECT 1 FROM session_barriers WHERE kind=$2 AND subject=$3 AND not_before>=$4)`, sessionHash(token), kind, subject, issued, now).Scan(&revoked)
	return revoked, e
}

// SessionTokenDigest is for trusted authentication adapters. Do not log or
// persist it in business/audit events; it cannot replace JWT authentication.
func SessionTokenDigest(token string) string { return sessionHash(token) }
