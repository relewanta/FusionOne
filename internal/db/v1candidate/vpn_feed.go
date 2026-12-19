package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"remnawave-fusion/internal/domain/entitlement"
)

// FeedSnapshot rechecks canonical rights and ALL current/retired native proofs
// under the account lock. Missing half of the combined profile is unavailable,
// never an implicitly new direct-only profile. No remote I/O holds this lock.
func (q *VPNQueue) FeedSnapshot(ctx context.Context, owner string) (entitlement.FeedSnapshot, error) {
	return q.feedSnapshot(ctx, owner, "")
}

// FeedSnapshotForHWID is the serving boundary for the combined subscription.
// It checks the SAME account registry for both identities, under the existing
// account/recovery transaction. It does not enroll a device or attest physics.
func (q *VPNQueue) FeedSnapshotForHWID(ctx context.Context, owner, hwidHash string) (entitlement.FeedSnapshot, error) {
	if !validFeedHWIDHash(hwidHash) {
		return entitlement.FeedSnapshot{}, ErrDeviceRegistry
	}
	return q.feedSnapshot(ctx, owner, hwidHash)
}

func validFeedHWIDHash(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

func (q *VPNQueue) feedSnapshot(ctx context.Context, owner, hwidHash string) (entitlement.FeedSnapshot, error) {
	var zero entitlement.FeedSnapshot
	if q == nil || q.driver == nil || q.driver.Ready(ctx) != nil {
		return zero, ErrActivationProof
	}
	tx, state, _, now, err := q.periods.begin(ctx, owner)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	terms, err := q.periods.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return zero, err
	}
	fail := func(e error) (entitlement.FeedSnapshot, error) {
		if commit := tx.Commit(); commit != nil {
			return zero, commit
		}
		return zero, e
	}
	if terms.Current == nil || terms.Current.AppliedAnchorVersion != terms.Current.AnchorVersion {
		return fail(ErrActivationProof)
	}
	if _, err = nativeActivationBoundary(ctx, tx, owner, terms, "", q.policy.AcceptStockObservations); err != nil {
		return fail(err)
	}
	if hwidHash != "" {
		var registered bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM registered_devices WHERE user_id=$1 AND hwid_hash=$2 AND state='registered' AND slot_no>0 AND slot_no<=$3)`, owner, hwidHash, terms.Devices).Scan(&registered); err != nil {
			return zero, err
		}
		if !registered {
			return fail(ErrDeviceRegistry)
		}
	}
	var hasTelegram bool
	if err = tx.QueryRowContext(ctx, `SELECT telegram_id IS NOT NULL FROM users WHERE id=$1`, owner).Scan(&hasTelegram); err != nil {
		return zero, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.mode,r.epoch,r.remote_ref,p.desired->'native'->>'enabled' FROM remote_identities r JOIN vpn_projection p ON p.identity_id=r.id WHERE r.user_id=$1 AND r.state='current' ORDER BY r.mode,r.id`, owner)
	if err != nil {
		return zero, err
	}
	out := entitlement.FeedSnapshot{OwnerID: owner, ExpiresAt: terms.Current.Period.End, Identities: []entitlement.FeedIdentity{}, HasTelegram: hasTelegram}
	for rows.Next() {
		var i entitlement.FeedIdentity
		var enabled sql.NullBool
		if err = rows.Scan(&i.ID, &i.Mode, &i.Epoch, &i.RemoteRef, &enabled); err != nil {
			rows.Close()
			return zero, err
		}
		if !enabled.Valid {
			rows.Close()
			return fail(ErrActivationProof)
		}
		i.NativeEnabled = enabled.Bool
		out.Identities = append(out.Identities, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return zero, err
	}
	if len(out.Identities) != 2 || out.Identities[0].Mode != "bypass" || out.Identities[1].Mode != "ordinary" {
		return fail(ErrActivationProof)
	}
	raw, err := json.Marshal(struct {
		Snapshot entitlement.FeedSnapshot
		HWIDHash string
	}{out, hwidHash})
	if err != nil {
		return zero, err
	}
	hash := sha256.Sum256(raw)
	out.Revision = hex.EncodeToString(hash[:])
	return out, tx.Commit()
}
