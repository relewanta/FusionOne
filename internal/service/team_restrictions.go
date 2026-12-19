package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"math"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"strconv"
	"time"
)

// RemoveTeamMember shares the bound restore/journal/emergency ports with
// session revocation. Current SQL owner/session/CAS/protected-admin checks run
// BEFORE the record hook; no public role-edit or recovery-grant route is added.
func (s *SessionRevocations) RemoveTeamMember(ctx context.Context, owner, target int, revision string) error {
	if s == nil || s.repo == nil || s.source == nil || s.now == nil || s.emergency == nil {
		return recovery.ErrPolicyRequired
	}
	p := actor.FromContext(ctx)
	if p.ID != strconv.Itoa(owner) || p.Authorize(actor.Owner, "") != nil {
		return actor.ErrForbidden
	}
	at := s.now()
	policy, err := s.source.ReadSessionPolicy(ctx)
	if err != nil || policy.Available(at) != nil {
		return auth.ErrRestoreSession
	}
	var intent recovery.SecurityIntent
	err = s.source.WithCurrentEpoch(ctx, policy.Epoch, at, func(bound context.Context) error {
		return s.repo.DeleteOwnerTeamMemberWithRestriction(bound, owner, target, revision, func(_ *repository.Repository, a *repository.AdminUser, stamp int64) error {
			subject := repository.AdminSecuritySubject(a)
			if subject == "" || stamp <= 0 || stamp == math.MaxInt64 {
				return repository.ErrOwnerOperationConflict
			}
			intent = recovery.SecurityIntent{Version: 1, OperationID: uuid.NewString(), SubjectKind: "admin", SubjectID: subject, Revision: stamp + 1, Kind: "role_remove", Actor: "staff:" + p.ID, Reason: "owner_team_removal", CreatedAt: at}
			if s.snapshotRestore {
				return nil
			}
			if s.journal == nil {
				return recovery.ErrSecurityPending
			}
			return s.journal.Record(bound, intent)
		})
	})
	if err == nil || intent.OperationID == "" {
		return err
	}
	local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	pending := s.repo.PendingSecurityRestriction(local, policy.Epoch, intent)
	reason := "uncertain_local_commit"
	cause := recovery.ErrSecurityResolution
	if errors.Is(err, recovery.ErrSecurityPending) {
		reason = "pending_external_protection"
		cause = recovery.ErrSecurityPending
	}
	return errors.Join(cause, err, pending, s.emergency(local, intent, reason))
}
