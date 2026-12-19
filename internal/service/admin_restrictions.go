package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"math"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"time"
)

type AdminRestrictions struct {
	SnapshotRestore bool
	Source          RestoreLinkSource
	Now             func() time.Time
	Journal         *recovery.SecurityJournal
	Emergency       recovery.SecurityEmergency
}

func (s *AdminSecurityService) WithR1Restrictions(binding *AdminRestrictions) (*AdminSecurityService, error) {
	if s == nil {
		return nil, recovery.ErrPolicyRequired
	}
	// Snapshot mode commits locally. Historical protected mode with no journal
	// stays closed; mixed policies are rejected rather than claiming protection.
	if binding == nil || binding.Emergency == nil || (binding.SnapshotRestore && binding.Journal != nil) {
		return nil, recovery.ErrPolicyRequired
	}
	clone := *s
	clone.r1Restrictions = true
	if binding.Now != nil {
		clone.now = binding.Now
	}
	if binding != nil {
		copy := *binding
		clone.restrictions = &copy
	}
	return &clone, nil
}
func (s *AdminSecurityService) recordAdminRestriction(ctx context.Context, a *repository.AdminUser, c AdminSecurityCommand) (recovery.SecurityIntent, error) {
	kind := ""
	switch c.Action {
	case "password":
		kind = "password_change"
	case "revoke_all":
		kind = "revoke_all"
	case "enable_mfa", "disable_mfa":
		kind = "auth_revision"
	default:
		return recovery.SecurityIntent{}, nil
	}
	if c.Action == "password" && (len(c.NewPassword) < 12 || len(c.NewPassword) > 72) {
		return recovery.SecurityIntent{}, ErrNewPassword
	}
	if c.Action == "enable_mfa" {
		if _, _, err := s.validatePendingMFAEnable(ctx, a.ID, c.Code); err != nil {
			return recovery.SecurityIntent{}, err
		}
	}
	parts := strings.Split(c.ExpectedRevision, ":")
	if len(parts) != 3 || parts[0] != "v1" {
		return recovery.SecurityIntent{}, repository.ErrOwnerOperationConflict
	}
	revision, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || revision <= 0 || revision == math.MaxInt64 {
		return recovery.SecurityIntent{}, repository.ErrOwnerOperationConflict
	}
	p := actor.FromContext(ctx)
	subject := repository.AdminSecuritySubject(a)
	if subject == "" || p.ID != strconv.Itoa(a.ID) || p.Authorize(actor.Support, "") != nil {
		return recovery.SecurityIntent{}, actor.ErrForbidden
	}
	intent := recovery.SecurityIntent{Version: 1, OperationID: uuid.NewString(), SubjectKind: "admin", SubjectID: subject, Revision: revision + 1, Kind: kind, Actor: "staff:" + p.ID, Reason: "staff_security_" + c.Action, CreatedAt: s.now().UTC()}
	if s.restrictions != nil && s.restrictions.SnapshotRestore {
		return intent, nil
	}
	if s.restrictions == nil || s.restrictions.Journal == nil {
		return intent, recovery.ErrSecurityPending
	}
	return intent, s.restrictions.Journal.Record(ctx, intent)
}
func (s *AdminSecurityService) emergencyAdminRestriction(ctx context.Context, root *repository.Repository, a *repository.AdminUser, intent recovery.SecurityIntent, cause error) error {
	local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	deny := root.RevokeAllSessions(local, "admin", strconv.Itoa(a.ID))
	if s.restrictions == nil {
		return errors.Join(cause, deny, recovery.ErrSecurityPending)
	}
	reason := "uncertain_local_commit"
	if errors.Is(cause, recovery.ErrSecurityPending) {
		reason = "pending_external_protection"
	}
	hold := s.restrictions.Emergency(local, intent, reason)
	var pending error
	if s.restrictions.Source != nil {
		policy, e := s.restrictions.Source.ReadSessionPolicy(local)
		if e != nil {
			pending = e
		} else {
			pending = root.PendingSecurityRestriction(local, policy.Epoch, intent)
		}
	}
	return errors.Join(cause, deny, hold, pending)
}
