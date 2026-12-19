package v1candidate

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"remnawave-fusion/internal/recovery"
)

func (s *CredentialRevoke) WithR1Restrictions(journal *recovery.SecurityJournal, reader *RestoreSessionReader) (*CredentialRevoke, error) {
	if s == nil || reader == nil || !s.q.UsesRestoreReader(reader) {
		return nil, ErrVPNUnavailable
	}
	clone := *s
	clone.securityJournal = journal
	clone.restoreReader = reader
	return &clone, nil
}

// Request's deferred transaction rollback runs BEFORE this emergency. Hold and
// local disabled desired state never pretend native terminal retirement. Existing
// identities/epochs, financial/quota/source history remain untouched.
func (s *CredentialRevoke) emergencyCredentialRestriction(ctx context.Context, c CredentialCommand, event recovery.SecurityIntent, reason string) error {
	if err := s.restoreReader.EmergencySecurity(ctx, event, reason); err != nil {
		return err
	}
	a := s.q.periods
	tx, state, _, now, err := a.beginWithFence(ctx, c.OwnerID, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if state == "enabled" {
		if _, err = tx.ExecContext(ctx, `UPDATE users SET access_state='recovery_hold',disabled_reason=$2,revision=revision+1 WHERE id=$1`, c.OwnerID, reason); err != nil {
			return err
		}
		state = "recovery_hold"
	}
	if _, err = a.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"owner_id": c.OwnerID, "command_id": c.ID, "protection": "pending"})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'system',$2,'credential_security_pending',$3,$4)`, uuid.NewString(), reason, string(raw), now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
