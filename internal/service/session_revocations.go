package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"reflect"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"strconv"
	"time"
)

type SessionRevocations struct {
	slots                   chan struct{}
	userExists              func(context.Context, uuid.UUID) error
	repo                    *repository.Repository
	source                  RestoreLinkSource
	journal                 *recovery.SecurityJournal
	snapshotRestore         bool
	emergency               recovery.SecurityEmergency
	adminSecret, userSecret string
	now                     func() time.Time
}

// WithSnapshotRestore selects the owner's ordinary snapshot model. Restrictions
// commit locally; a later snapshot restore may lose them. Authorization, epoch
// fences, SQL tombstones and uncertain-commit handling remain mandatory.
func (s *SessionRevocations) WithSnapshotRestore() (*SessionRevocations, error) {
	if s == nil {
		return nil, recovery.ErrPolicyRequired
	}
	clone := *s
	clone.snapshotRestore = true
	clone.journal = nil
	return &clone, nil
}

func NewSessionRevocations(repo *repository.Repository, source RestoreLinkSource, journal *recovery.SecurityJournal, emergency recovery.SecurityEmergency, adminSecret, userSecret string, now func() time.Time) (*SessionRevocations, error) {
	if repo == nil || source == nil || (reflect.ValueOf(source).Kind() == reflect.Pointer && reflect.ValueOf(source).IsNil()) || emergency == nil || now == nil || len(adminSecret) < 32 || len(userSecret) < 32 {
		return nil, recovery.ErrPolicyRequired
	}
	return &SessionRevocations{slots: make(chan struct{}, 2), repo: repo, source: source, journal: journal, emergency: emergency, adminSecret: adminSecret, userSecret: userSecret, now: now, userExists: func(ctx context.Context, id uuid.UUID) error { _, err := repo.User.GetByID(ctx, id); return err }}, nil
}

// WithUserLookup replaces only identity lookup for canonical assembly. All
// restrictive journal, primary tombstone and emergency hold semantics stay shared.
func (s *SessionRevocations) WithUserLookup(lookup func(context.Context, uuid.UUID) error) (*SessionRevocations, error) {
	if s == nil || lookup == nil {
		return nil, recovery.ErrPolicyRequired
	}
	clone := *s
	clone.userExists = lookup
	return &clone, nil
}

// Logout authenticates the exact current-epoch bearer, records its restriction
// under the restore fence, and ACKs only after local tombstone commit. Independent
// HTTP retries may record separate restrictive operation IDs; the local token
// tombstone is idempotent. Journal authorization must not take an exclusive
// primary policy lock inside this shared callback.
func (s *SessionRevocations) Logout(ctx context.Context, kind, token string) error {
	if s == nil || s.source == nil || s.repo == nil || s.now == nil || s.emergency == nil {
		return recovery.ErrPolicyRequired
	}
	if (kind != "admin" && kind != "user") || token == "" || len(token) > 8192 {
		return auth.ErrRestoreSession
	}
	// A logout holds a recovery-fence connection while journal authorization and
	// the local tombstone need another primary connection. Bound that fan-out
	// before taking the fence so concurrent logouts cannot exhaust the pool.
	if s.slots == nil {
		return recovery.ErrPolicyRequired
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	at := s.now()
	p, err := s.source.ReadSessionPolicy(ctx)
	if err != nil || p.Available(at) != nil {
		return auth.ErrRestoreSession
	}
	var subject string
	var expires, issued time.Time
	var adminID int
	if kind == "admin" {
		c, e := p.ValidateAdmin(token, s.adminSecret, at)
		if e != nil {
			return e
		}
		adminID = c.ID
		issued = c.SessionIssuedAt()
		expires = c.ExpiresAt.Time
	} else {
		c, e := p.ValidateUser(token, s.userSecret, at)
		if e != nil {
			return e
		}
		subject = c.UserID.String()
		issued = c.SessionIssuedAt()
		expires = c.ExpiresAt.Time
	}
	var intent recovery.SecurityIntent
	err = s.source.WithCurrentEpoch(ctx, p.Epoch, at, func(bound context.Context) error {
		principal := actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: subject}
		if kind == "admin" {
			a, e := s.repo.AdminUser.GetByID(bound, adminID)
			if e != nil {
				return e
			}
			subject = repository.AdminSecuritySubject(a)
			if subject == "" {
				return auth.ErrRestoreSession
			}
			principal = actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(a.ID), Role: a.Role}
		} else {
			if e := s.userExists(bound, uuid.MustParse(subject)); e != nil {
				return e
			}
		}
		bound = actor.WithContext(bound, principal)
		intent = recovery.SecurityIntent{Version: 1, OperationID: uuid.NewString(), SubjectKind: kind, SubjectID: subject, Revision: issued.UnixMicro(), Kind: "logout", SessionHash: repository.SessionTokenDigest(token), Actor: string(principal.Kind) + ":" + principal.ID, Reason: "authenticated_logout", CreatedAt: at}
		if s.snapshotRestore {
			return s.repo.RevokeSession(bound, token, expires)
		}
		if s.journal == nil {
			return recovery.ErrSecurityPending
		}
		if e := s.journal.Record(bound, intent); e != nil {
			return e
		}
		return s.repo.RevokeSession(bound, token, expires)
	})
	if err == nil || intent.OperationID == "" {
		return err
	}
	// Primary/shared and local command locks have all been released here.
	local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	pending := s.repo.PendingSecurityRestriction(local, p.Epoch, intent)
	deny := s.repo.RevokeSession(local, token, expires)
	reason := "uncertain_local_commit"
	cause := recovery.ErrSecurityResolution
	if errors.Is(err, recovery.ErrSecurityPending) {
		reason = "pending_external_protection"
		cause = recovery.ErrSecurityPending
	}
	return errors.Join(cause, err, pending, deny, s.emergency(local, intent, reason))
}
