package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrIdentity = errors.New("canonical_identity_unavailable")
var ErrIdentityConflict = errors.New("canonical_identity_conflict")

// Identity carries authentication attributes only; commercial rights are read
// from canonical period/device/quota stores, never expire_at/devices_count.
type Identity struct {
	ID                  uuid.UUID      `json:"id"`
	Email               sql.NullString `json:"-"`
	TelegramID          sql.NullInt64  `json:"-"`
	State               string         `json:"access_state"`
	Revision            int64          `json:"revision"`
	OnboardingCompleted bool           `json:"onboarding_completed"`
}

type Identities struct{ db *sql.DB }

func NewIdentities(ctx context.Context, db *sql.DB) (*Identities, error) {
	if db == nil || Verify(ctx, db, Fingerprint()) != nil {
		return nil, ErrIdentity
	}
	return &Identities{db}, nil
}

const identitySelect = `SELECT id,verified_email,telegram_id,access_state,revision,onboarding_completed FROM users`

func readIdentity(row *sql.Row) (Identity, error) {
	var u Identity
	err := row.Scan(&u.ID, &u.Email, &u.TelegramID, &u.State, &u.Revision, &u.OnboardingCompleted)
	if err != nil || u.ID == uuid.Nil || u.State != "enabled" || u.Revision <= 0 {
		return Identity{}, ErrIdentity
	}
	return u, nil
}
func (s *Identities) ByID(ctx context.Context, id uuid.UUID) (Identity, error) {
	if id == uuid.Nil {
		return Identity{}, ErrIdentity
	}
	return readIdentity(s.db.QueryRowContext(ctx, identitySelect+` WHERE id=$1`, id))
}

// Trusted Telegram transport supplies the sender; a command never creates or
// relinks an identity. Disabled accounts use the same rejection as other reads.
func (s *Identities) ByTelegramID(ctx context.Context, id int64) (Identity, error) {
	if id <= 0 {
		return Identity{}, ErrIdentity
	}
	return readIdentity(s.db.QueryRowContext(ctx, identitySelect+` WHERE telegram_id=$1`, id))
}
func CanonicalEmail(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || len(v) > 254 {
		return "", ErrIdentity
	}
	return v, nil
}

// Caller must verify OTP/assertion and hold the current recovery epoch fence.
// Existing disabled/banned users are never re-enabled by a new login.
func (s *Identities) EnsureTelegram(ctx context.Context, id int64) (Identity, error) {
	if id <= 0 {
		return Identity{}, ErrIdentity
	}
	return s.ensure(ctx, "telegram_id", id)
}
func (s *Identities) EnsureEmail(ctx context.Context, email string) (Identity, error) {
	v, err := CanonicalEmail(email)
	if err != nil {
		return Identity{}, err
	}
	return s.ensure(ctx, "verified_email", v)
}

// LinkVerifiedEmail attaches an OTP-verified email to exactly this account.
// It never merges users or takes an identity from another account. The user
// revision advances so quotes created before the identity change become stale.
func (s *Identities) LinkVerifiedEmail(ctx context.Context, id uuid.UUID, email string) error {
	v, err := CanonicalEmail(email)
	if err != nil || id == uuid.Nil {
		return ErrIdentity
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ErrIdentity
	}
	defer tx.Rollback()
	var current sql.NullString
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT verified_email,access_state FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&current, &state); err != nil {
		return ErrIdentity
	}
	if state != "enabled" {
		return ErrIdentity
	}
	if current.Valid {
		if current.String == v {
			return tx.Commit()
		}
		return ErrIdentityConflict
	}
	res, err := tx.ExecContext(ctx, `UPDATE users SET verified_email=$2,revision=revision+1 WHERE id=$1 AND verified_email IS NULL AND access_state='enabled'`, id, v)
	if err != nil {
		if conflict, ok := err.(*pq.Error); ok && conflict.Code == "23505" {
			return ErrIdentityConflict
		}
		return ErrIdentity
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return ErrIdentity
	}
	return tx.Commit()
}
func (s *Identities) ensure(ctx context.Context, column string, value any) (Identity, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Identity{}, ErrIdentity
	}
	defer tx.Rollback()
	// Column is a closed internal choice, never request SQL.
	if column != "verified_email" && column != "telegram_id" {
		return Identity{}, ErrIdentity
	}
	source := "email_otp"
	if column == "telegram_id" {
		source = "telegram_assertion"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO users(id,`+column+`,access_state,revision,signup_source) VALUES($1,$2,'enabled',1,$3) ON CONFLICT(`+column+`) DO NOTHING`, uuid.NewString(), value, source)
	if err != nil {
		return Identity{}, ErrIdentity
	}
	u, err := readIdentity(tx.QueryRowContext(ctx, identitySelect+` WHERE `+column+`=$1 FOR UPDATE`, value))
	if err != nil {
		return Identity{}, err
	}
	var denied bool
	if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind IN ('ban','auth_revision','password_change','role_remove'))`, u.ID.String()).Scan(&denied) != nil || denied {
		return Identity{}, ErrIdentity
	}
	if tx.Commit() != nil {
		return Identity{}, ErrIdentity
	}
	return u, nil
}
