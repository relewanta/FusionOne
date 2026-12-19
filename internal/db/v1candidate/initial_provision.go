package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
)

const InitialProvisionWorker = "canonical-initial-provision"

type InitialProvisioner struct {
	q        *VPNQueue
	provider CredentialProvisioner
	reader   *RestoreSessionReader
}
type initialPlan struct {
	OwnerID, RestoreEpoch string
	New                   []CredentialProvisionScope
}

func NewInitialProvisioner(q *VPNQueue, p CredentialProvisioner, r *RestoreSessionReader) (*InitialProvisioner, error) {
	if q == nil || q.periods == nil || q.driver == nil || p == nil || r == nil || r.db != q.periods.db {
		return nil, ErrVPNUnavailable
	}
	return &InitialProvisioner{q, p, r}, nil
}
func initialID(owner, epoch, stage string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:initial:"+owner+":"+epoch+":"+stage)).String()
}

// Read only existing source rights. Initial setup never creates a period, gives
// money/GB, replaces an existing identity, or authorizes an enabled remote call.
func (w *InitialProvisioner) guard(ctx context.Context, tx *sql.Tx, owner, state string, now time.Time) (string, error) {
	var epoch string
	var available, blocked bool
	if err := tx.QueryRowContext(ctx, `SELECT restore_epoch,NOT recovery_hold AND restore_completed_at<=$1 FROM security_recovery_state WHERE singleton`, now).Scan(&epoch, &available); err != nil {
		return "", err
	}
	if !available || state != "enabled" {
		return "", ErrVPNUnavailable
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind='ban') OR EXISTS(SELECT 1 FROM admin_audit WHERE action='credential_revoke_requested' AND safe_diff->>'owner_id'=$1)`, owner).Scan(&blocked); err != nil {
		return "", err
	}
	if blocked {
		return "", ErrVPNUnavailable
	}
	terms, err := w.q.periods.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return "", err
	}
	if terms.Current == nil || !terms.Current.Period.End.After(now) || terms.Current.Period.Start.After(now) || terms.Devices < 3 || terms.Devices > 10 {
		return "", ErrVPNNoWork
	}
	return epoch, nil
}

func (w *InitialProvisioner) plan(ctx context.Context, owner string) (initialPlan, error) {
	tx, state, _, now, err := w.q.periods.beginWithFence(ctx, owner, true)
	if err != nil {
		return initialPlan{}, err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM remote_identities WHERE user_id=$1)`, owner).Scan(&exists); err != nil {
		return initialPlan{}, err
	}
	if exists {
		return initialPlan{}, ErrVPNNoWork
	}
	epoch, err := w.guard(ctx, tx, owner, state, now)
	if err != nil {
		return initialPlan{}, err
	}
	var recent bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='credential_initial_attempted' AND safe_diff->>'owner_id'=$1 AND safe_diff->>'restore_epoch'=$2 AND occurred_at>$3)`, owner, epoch, now.Add(-time.Minute)).Scan(&recent); err != nil {
		return initialPlan{}, err
	}
	if recent {
		return initialPlan{}, ErrVPNBusy
	}
	command := initialID(owner, epoch, "command")
	p := initialPlan{OwnerID: owner, RestoreEpoch: epoch}
	for _, mode := range []string{"ordinary", "bypass"} {
		p.New = append(p.New, CredentialProvisionScope{CommandID: command, OwnerID: owner, RestoreEpoch: epoch, IdentityID: initialID(owner, epoch, mode), Mode: mode, Epoch: 1})
	}
	raw, _ := json.Marshal(p)
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'initial_disabled_only','credential_initial_planned',$3,$4) ON CONFLICT(id) DO NOTHING`, initialID(owner, epoch, "plan"), InitialProvisionWorker, string(raw), now); err != nil {
		return p, err
	}
	var stored []byte
	if err = tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='credential_initial_planned'`, initialID(owner, epoch, "plan")).Scan(&stored); err != nil {
		return p, err
	}
	var saved initialPlan
	if json.Unmarshal(stored, &saved) != nil {
		return p, ErrVPNStale
	}
	expected, _ := json.Marshal(saved)
	if string(expected) != string(raw) {
		return p, ErrVPNStale
	}
	meta, _ := json.Marshal(map[string]string{"owner_id": owner, "restore_epoch": epoch})
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'bounded_initial_attempt','credential_initial_attempted',$3,$4)`, uuid.NewString(), InitialProvisionWorker, string(meta), now); err != nil {
		return p, err
	}
	return p, tx.Commit()
}

func (w *InitialProvisioner) provision(ctx context.Context, owner string) error {
	p, err := w.plan(ctx, owner)
	if err != nil {
		return err
	}
	observed := make([]CredentialProvisioned, len(p.New))
	at, err := w.q.periods.readTime(ctx)
	if err != nil {
		return err
	}
	err = w.reader.WithCurrentEpoch(ctx, p.RestoreEpoch, at, func(bound context.Context) error {
		for i, scope := range p.New {
			call, cancel := context.WithTimeout(bound, 8*time.Second)
			v, e := w.provider.EnsureDisabled(call, scope)
			cancel()
			if e != nil {
				return ErrVPNUnknown
			}
			if v.RemoteRef == "" || len(v.RemoteRef) > 256 || strings.ContainsAny(v.RemoteRef, "\r\n\t ") || strings.Contains(v.RemoteRef, "://") || !safeEvidenceRef.MatchString(v.Reference) || w.provider.VerifyDisabled(scope, v) != nil {
				return ErrVPNStale
			}
			observed[i] = v
		}
		return nil
	})
	if err != nil {
		return err
	}
	tx, state, _, now, err := w.q.periods.beginWithFence(ctx, owner, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	epoch, err := w.guard(ctx, tx, owner, state, now)
	if err != nil {
		return err
	}
	if epoch != p.RestoreEpoch {
		return ErrVPNStale
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM remote_identities WHERE user_id=$1)`, owner).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrVPNStale
	}
	for i, scope := range p.New {
		if _, err = tx.ExecContext(ctx, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,$3,1,$4,'current')`, scope.IdentityID, owner, scope.Mode, observed[i].RemoteRef); err != nil {
			return err
		}
		if scope.Mode == "bypass" {
			if _, err = tx.ExecContext(ctx, `UPDATE bypass_accounts SET remote_identity=$2 WHERE user_id=$1 AND remote_identity IS NULL AND generation_closed AND quota_generation=0 AND counter_epoch=1 AND raw_highwater=0 AND billable_used_bytes=0`, owner, scope.IdentityID); err != nil {
				return err
			}
		}
	}
	raw, _ := json.Marshal(p)
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'disabled_pair_pending_apply','credential_initial_published',$3,$4)`, initialID(owner, epoch, "published"), InitialProvisionWorker, string(raw), now); err != nil {
		return err
	}
	if _, err = w.q.periods.refresh(ctx, tx, owner, state, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (w *InitialProvisioner) OwnsQueue(q *VPNQueue) bool { return w != nil && w.q == q }

// One small fair batch per existing scheduler tick; failure of one owner does
// not block already provisioned users' disable/expiry queue. No network in TX.
func (w *InitialProvisioner) Run(ctx context.Context) error {
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != InitialProvisionWorker || p.AccountID != "" {
		return actor.ErrForbidden
	}
	policy, err := w.reader.ReadSessionPolicy(ctx)
	if err != nil {
		return err
	}
	now, err := w.q.periods.readTime(ctx)
	if err != nil {
		return err
	}
	if err = policy.Available(now); err != nil {
		return err
	}
	rows, err := w.q.periods.db.QueryContext(ctx, `SELECT u.id FROM users u WHERE u.access_state='enabled' AND NOT EXISTS(SELECT 1 FROM remote_identities r WHERE r.user_id=u.id)
 AND NOT EXISTS(SELECT 1 FROM security_restrictions b WHERE b.subject_kind='user' AND b.subject_id=u.id::text AND b.kind='ban')
 AND NOT EXISTS(SELECT 1 FROM admin_audit a WHERE a.action='credential_revoke_requested' AND a.safe_diff->>'owner_id'=u.id::text)
 AND EXISTS(SELECT 1 FROM access_periods p WHERE p.user_id=u.id AND p.state IN ('active','pending_activation') AND p.starts_at<=$1 AND p.ends_at>$1 AND p.base_devices+p.paid_devices BETWEEN 3 AND 10)
 AND NOT EXISTS(SELECT 1 FROM admin_audit a WHERE a.action='credential_initial_attempted' AND a.safe_diff->>'owner_id'=u.id::text AND a.safe_diff->>'restore_epoch'=$2 AND a.occurred_at>$3)
 ORDER BY (SELECT max(a.occurred_at) FROM admin_audit a WHERE a.action='credential_initial_attempted' AND a.safe_diff->>'owner_id'=u.id::text) NULLS FIRST,u.created_at,u.id LIMIT 2`, now, policy.Epoch, now.Add(-time.Minute))
	if err != nil {
		return err
	}
	var owners []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		owners = append(owners, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var pending error
	for _, owner := range owners {
		if err = ctx.Err(); err != nil {
			return errors.Join(pending, err)
		}
		err = w.provision(ctx, owner)
		if err != nil && !errors.Is(err, ErrVPNNoWork) && !errors.Is(err, ErrVPNBusy) {
			pending = errors.Join(pending, err)
		}
	}
	return pending
}
