package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"remnawave-fusion/internal/recovery"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
)

// Local transaction-bound current permission/session verifier; never a client
// flag. Must require explicit credential-revoke permission in addition to role.
type CredentialAuthority interface {
	AuthorizeCredentialRevoke(context.Context, *sql.Tx, actor.Principal, string, time.Time) error
}
type CredentialCommand struct {
	ID, OwnerID, Reason string
	ExpectedRevision    int64
}
type CredentialRevoke struct {
	securityJournal *recovery.SecurityJournal
	restoreReader   *RestoreSessionReader
	q               *VPNQueue
	provisioner     CredentialProvisioner
	authority       CredentialAuthority
}
type revokeIdentity struct {
	ID    string `json:"id"`
	Epoch int64  `json:"epoch"`
}
type revokeIntent struct {
	OwnerID      string           `json:"owner_id"`
	RestoreEpoch string           `json:"restore_epoch"`
	Revision     int64            `json:"revision"`
	Identities   []revokeIdentity `json:"identities"`
}

func NewCredentialRevoke(q *VPNQueue, authority CredentialAuthority) (*CredentialRevoke, error) {
	if q == nil || q.periods == nil {
		return nil, ErrVPNUnavailable
	}
	return &CredentialRevoke{q: q, authority: authority}, nil
}
func (s *CredentialRevoke) authorize(ctx context.Context, tx *sql.Tx, owner string, now time.Time) error {
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return actor.ErrForbidden
	}
	return s.authority.AuthorizeCredentialRevoke(ctx, tx, p, owner, now)
}

// Request durably fences the exact existing identity IDs in BOTH modes. Source
// rights, quota, expiry and device allocation are untouched. A restart/refresh
// cannot reopen these IDs. This intent is not physical credential-revoke proof.
func (s *CredentialRevoke) Request(ctx context.Context, c CredentialCommand) (err error) {
	if s == nil || s.q == nil {
		return ErrVPNUnavailable
	}
	var protected []recovery.SecurityIntent
	defer func() {
		if err == nil || len(protected) == 0 || s.restoreReader == nil {
			return
		}
		cause := recovery.ErrSecurityResolution
		reason := "uncertain_local_commit"
		if errors.Is(err, recovery.ErrSecurityPending) {
			cause = recovery.ErrSecurityPending
			reason = "pending_external_protection"
		}
		local, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		err = errors.Join(cause, err, s.emergencyCredentialRestriction(local, c, protected[0], reason))
	}()

	if !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || !safeEvidenceRef.MatchString(c.Reason) || c.ExpectedRevision <= 0 {
		return ErrVPNStale
	}
	tx, state, revision, now, err := s.q.periods.beginWithFence(ctx, c.OwnerID, s.restoreReader != nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, c.OwnerID, now); err != nil {
		return err
	}
	var old []byte
	var who, reason, action string
	err = tx.QueryRowContext(ctx, `SELECT actor,reason,action,safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&who, &reason, &action, &old)
	if err == nil {
		var prior revokeIntent
		if json.Unmarshal(old, &prior) != nil || action != "credential_revoke_requested" || who != actor.FromContext(ctx).ID || reason != c.Reason || prior.OwnerID != c.OwnerID || prior.Revision != c.ExpectedRevision {
			return ErrVPNStale
		}
		return tx.Commit()
	}
	if err != sql.ErrNoRows {
		return err
	}
	if revision != c.ExpectedRevision {
		return ErrVPNStale
	}
	var epoch string
	var hold bool
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil || hold {
		return ErrVPNUnavailable
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,epoch FROM remote_identities WHERE user_id=$1 ORDER BY id FOR UPDATE`, c.OwnerID)
	if err != nil {
		return err
	}
	intent := revokeIntent{OwnerID: c.OwnerID, RestoreEpoch: epoch, Revision: revision, Identities: []revokeIdentity{}}
	for rows.Next() {
		var i revokeIdentity
		if err = rows.Scan(&i.ID, &i.Epoch); err != nil {
			rows.Close()
			return err
		}
		intent.Identities = append(intent.Identities, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(intent.Identities) == 0 {
		return ErrVPNUnavailable
	}
	if s.restoreReader != nil {
		for _, identity := range intent.Identities {
			id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("security-credential:%s:%s:%d", c.ID, identity.ID, identity.Epoch)))
			event := recovery.SecurityIntent{Version: 1, OperationID: id.String(), SubjectKind: "remote_identity", SubjectID: identity.ID, Revision: revision, Kind: "vpn_retire", RetiredEpoch: identity.Epoch, Actor: "staff:" + actor.FromContext(ctx).ID, Reason: c.Reason, CreatedAt: now}
			protected = append(protected, event)
			if s.securityJournal == nil {
				return recovery.ErrSecurityPending
			}
			if e := s.securityJournal.Record(ctx, event); e != nil {
				return e
			}
		}
	}
	raw, _ := json.Marshal(intent)
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,'credential_revoke_requested',$4,$5)`, c.ID, actor.FromContext(ctx).ID, c.Reason, string(raw), now); err != nil {
		return err
	}
	if a := s.q.periods; a.quota != nil {
		counter, e := readCounter(ctx, tx, c.OwnerID)
		if e != nil {
			return e
		}
		if !counter.Closed {
			if err = a.quotaCloseTx(ctx, tx, c.OwnerID, counter.Generation, now); err != nil {
				return err
			}
		}
	}
	if _, err = s.q.periods.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return err
	}
	return tx.Commit()
}

// Retire is only a local tombstone step after all old native writes are terminal
// and the bypass counter is settled. Physical old-config failure/new-key success
// still require the supported native credential mechanism and real acceptance.
func (s *CredentialRevoke) Retire(ctx context.Context, owner, command string) error {
	if !validCatalogID(command) {
		return ErrVPNStale
	}
	tx, state, _, now, err := s.q.periods.begin(ctx, owner)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, now); err != nil {
		return err
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_revoke_requested'`, command).Scan(&raw); err != nil {
		return err
	}
	var intent revokeIntent
	if json.Unmarshal(raw, &intent) != nil || intent.OwnerID != owner || len(intent.Identities) == 0 {
		return ErrVPNStale
	}
	var epoch string
	var hold bool
	if err = tx.QueryRowContext(ctx, `SELECT restore_epoch,recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&epoch, &hold); err != nil || hold || epoch != intent.RestoreEpoch {
		return ErrVPNUnavailable
	}
	if s.q.driver == nil {
		return ErrVPNUnavailable
	}
	if s.q.periods.quota != nil {
		counter, e := readCounter(ctx, tx, owner)
		if e != nil {
			return e
		}
		if !counter.Closed {
			return ErrQuotaBarrier
		}
	}
	for _, i := range intent.Identities {
		var currentEpoch int64
		var open bool
		if err = tx.QueryRowContext(ctx, `SELECT epoch FROM remote_identities WHERE id=$1 AND user_id=$2 FOR UPDATE`, i.ID, owner).Scan(&currentEpoch); err != nil {
			return err
		}
		if currentEpoch != i.Epoch {
			return ErrVPNStale
		}
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vpn_write_attempts WHERE identity_id=$1 AND phase<>'terminal')`, i.ID).Scan(&open); err != nil {
			return err
		}
		if open || !terminalDisabled(ctx, tx, i.ID, epoch) {
			return ErrVPNTerminal
		}
	}
	for _, i := range intent.Identities {
		if _, err = tx.ExecContext(ctx, `UPDATE remote_identities SET state='retired' WHERE id=$1 AND user_id=$2`, i.ID, owner); err != nil {
			return err
		}
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:credential-retired:"+command))
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'terminal_disabled_tombstones','credential_retired',$3,$4) ON CONFLICT(id) DO NOTHING`, id, actor.FromContext(ctx).ID, string(raw), now); err != nil {
		return err
	}
	if _, err = s.q.periods.refresh(ctx, tx, owner, state, now); err != nil {
		return err
	}
	return tx.Commit()
}
