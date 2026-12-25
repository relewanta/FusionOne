package v1candidate

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

var ErrOfflineOrderRecovery = errors.New("offline_order_recovery_requires_verified_binding")

// OfflineOrderAuthority verifies independent owner/key custody and complete
// inventory for this epoch and capsule. It must not trust restored staff roles
// or a capsule's identity assertion. It uses the supplied transaction, with no
// remote I/O. Missing evidence denies import; there is no runtime implementation.
type OfflineOrderAuthority interface {
	VerifyRecoveredOrder(context.Context, *sql.Tx, string, recovery.Envelope, recovery.ServerContext, time.Time) error
}

type OfflineOrderRecovery struct {
	db        *sql.DB
	authority OfflineOrderAuthority
	now       func() time.Time
}

func NewOfflineOrderRecovery(db *sql.DB, authority OfflineOrderAuthority, now func() time.Time) (*OfflineOrderRecovery, error) {
	if db == nil || authority == nil || (reflect.ValueOf(authority).Kind() == reflect.Pointer && reflect.ValueOf(authority).IsNil()) || now == nil {
		return nil, ErrOfflineOrderRecovery
	}
	return &OfflineOrderRecovery{db, authority, now}, nil
}

// Import reconstructs immutable metadata only, never payment/grant authority.
// The private key is supplied only by the offline caller and is not retained.
// Call only while ingress/workers remain stopped under the fresh restore hold.
// Actual authoritative money replay follows the completed security barrier.
func (s *OfflineOrderRecovery) Import(ctx context.Context, epoch, expectedOwner string, envelope, intent recovery.Envelope, key *rsa.PrivateKey, status payment.ExactStatus) (bool, error) {
	if !validCatalogID(epoch) || !validCatalogID(expectedOwner) || key == nil {
		return false, ErrOfflineOrderRecovery
	}
	plain, err := recovery.OpenUnverified(key, envelope)
	if err != nil {
		return false, err
	}
	defer clear(plain)
	prepared, err := recovery.DecodePreparedUnverified(envelope, plain, expectedOwner, orderdraft.VerifyRecoverySnapshot)
	if err != nil {
		return false, err
	}
	intentPlain, err := recovery.OpenUnverified(key, intent)
	if err != nil {
		return false, err
	}
	defer clear(intentPlain)
	attempt, err := recovery.DecodeCreateIntentUnverified(envelope, intent, intentPlain)
	if err != nil {
		return false, err
	}
	c := prepared.UnverifiedServerContext()
	e, merchant, external, err := status.Values()
	if err != nil || status.State() != "CONFIRMED" || e.OrderID != c.OrderID || e.OwnerID != c.OwnerID || e.SnapshotHash != c.SnapshotHash || e.AmountMinor != c.AmountMinor || e.Currency != c.Currency || e.AccountRevision != c.AccountRevision || !e.ValidUntil.Equal(c.ValidUntil) || !validCatalogID(e.AttemptID) || attempt.ID != e.AttemptID || attempt.Provider != "platega" || attempt.Merchant != merchant || attempt.CreatedAt.Before(c.CreatedAt) {
		return false, ErrOfflineOrderRecovery
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	if now.IsZero() || attempt.CreatedAt.After(now) {
		return false, ErrOfflineOrderRecovery
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return false, err
	}
	var current string
	var held bool
	var completed sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold,restore_completed_at FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&current, &held, &completed); err != nil {
		return false, err
	}
	if current != epoch || !held || completed.Valid {
		return false, ErrOfflineOrderRecovery
	}
	// Lock the existing identity, but never change its restored/replayed revision,
	// credentials or restrictive state to match an older commercial capsule.
	var owner string
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, expectedOwner).Scan(&owner); err != nil {
		return false, err
	}
	if err = s.authority.VerifyRecoveredOrder(ctx, tx, epoch, envelope, c, now); err != nil {
		return false, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at,payment_method) VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,'operator','resolution_required',ARRAY['view','resolve'],$10,$11) ON CONFLICT(id) DO NOTHING`, c.OrderID, c.OwnerID, c.Kind, string(c.Snapshot), c.SnapshotHash, c.AmountMinor, c.Currency, c.ValidUntil, c.AccountRevision, c.CreatedAt, c.PaymentMethod)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID))
	if err != nil {
		return false, err
	}
	if d.Quote.Hash() != c.SnapshotHash || d.AccountRevision != c.AccountRevision || !d.CreatedAt.Equal(c.CreatedAt) || !d.ValidUntil.Equal(c.ValidUntil) {
		return false, ErrOfflineOrderRecovery
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state,provider_status,created_at,recovery_context) VALUES($1,$2,$3,'platega',$4,$5,'unknown','CONFIRMED',$6,$7) ON CONFLICT(id) DO NOTHING`, e.AttemptID, c.OrderID, c.OwnerID, merchant, external, attempt.CreatedAt, string(raw))
	if err != nil {
		return false, err
	}
	a, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, e.AttemptID, c.OwnerID))
	if err != nil {
		return false, err
	}
	stored, err := json.Marshal(a.Prepared.UnverifiedServerContext())
	if err != nil {
		return false, err
	}
	if a.OrderID != c.OrderID || a.Provider != "platega" || a.Merchant != merchant || a.ExternalTx != external || !a.CreatedAt.Equal(attempt.CreatedAt) || string(stored) != string(raw) {
		return false, ErrOfflineOrderRecovery
	}
	auditID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("offline-order-recovery:"+epoch+":"+e.AttemptID))
	diff, _ := json.Marshal(map[string]string{"capsule_hash": envelope.CipherHash(), "intent_hash": intent.CipherHash(), "snapshot_hash": c.SnapshotHash})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'offline-owner','verified_recovery_binding','offline_order_recovered',$2,$3) ON CONFLICT(id) DO NOTHING`, auditID, string(diff), now)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return n == 0, nil
}
