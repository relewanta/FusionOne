package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"strconv"
	"strings"
	"time"
)

var ErrBenefitSource = errors.New("canonical_benefit_source_required")

// BenefitRequest is an adapter command, never trusted authorization or tariff
// configuration. An automation rule has one execution per account, as before.
type BenefitRequest struct {
	OwnerID, Kind, RuleID, Reason string
	RequestedDays                 int64
	sampledAt                     time.Time // allocator transaction time, never supplied by a caller
}
type ApprovedBenefit struct {
	Policy catalog.ServerPolicy
	Days   int64
}

// Must check current consent, bans, enabled/pending trial or active eligible
// automation, scope and approved budget using THIS transaction. For replay,
// validate current permission but return the frozen original terms. No remote IO.
// Completion/execution is the unique sourced period, not a second best-effort log.
type BenefitAuthority interface {
	AuthorizeBenefit(context.Context, *sql.Tx, actor.Principal, BenefitRequest, *PeriodTerms) (ApprovedBenefit, error)
}
type benefitCompletion interface {
	CompleteBenefit(context.Context, *sql.Tx, BenefitRequest, PeriodTerms, time.Time) error
}
type Benefits struct {
	a         *PeriodAllocator
	authority BenefitAuthority
}

func NewBenefits(a *PeriodAllocator, authority BenefitAuthority) (*Benefits, error) {
	if a == nil {
		return nil, ErrBenefitSource
	}
	return &Benefits{a, authority}, nil
}
func (b *Benefits) GrantInitialBenefit(ctx context.Context, owner uuid.UUID) error {
	return b.grant(ctx, BenefitRequest{OwnerID: owner.String(), Kind: "trial"})
}
func (b *Benefits) GrantBenefit(ctx context.Context, owner uuid.UUID, kind, reason string, days int) error {
	if kind == "initial_trial" {
		return b.GrantInitialBenefit(ctx, owner)
	}
	if !strings.HasPrefix(kind, "automation:") || days <= 0 {
		return ErrBenefitSource
	}
	rule := strings.TrimPrefix(kind, "automation:")
	n, err := strconv.ParseInt(rule, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != rule {
		return ErrBenefitSource
	}
	return b.grant(ctx, BenefitRequest{OwnerID: owner.String(), Kind: "automation", RuleID: rule, Reason: reason, RequestedDays: int64(days)})
}
func (b *Benefits) grant(ctx context.Context, request BenefitRequest) error {
	if request.OwnerID == uuid.Nil.String() || b.authority == nil || actor.FromContext(ctx).ID == "" {
		return ErrBenefitSource
	}
	tx, state, revision, now, err := b.a.beginWithFence(ctx, request.OwnerID, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	request.sampledAt = now
	if state != "enabled" {
		return ErrAllocationResolution
	}
	ref := request.OwnerID + ":initial_trial"
	if request.Kind == "automation" {
		ref = request.OwnerID + ":automation:" + request.RuleID
	}
	source := entitlement.Source{Kind: request.Kind, Ref: ref, Actor: actor.FromContext(ctx).ID, Reason: request.Kind}
	periods, err := loadPeriods(ctx, tx, request.OwnerID)
	if err != nil {
		return err
	}
	existing := findSource(periods, source)
	approved, err := b.authority.AuthorizeBenefit(ctx, tx, actor.FromContext(ctx), request, existing)
	if err != nil {
		return err
	}
	policy, err := catalog.NewPolicy(approved.Policy)
	if err != nil {
		return err
	}
	if existing != nil {
		// Retry may run on another authenticated worker, but provenance is immutable.
		source = existing.Period.Source
	} else if err = requireSafePolicy(ctx, tx, policy.Hash(), now); err != nil {
		return err
	}
	right, err := b.a.grantNonpaidTx(ctx, tx, request.OwnerID, source, policy, approved.Days, state, revision, now)
	if err != nil {
		return err
	}
	if completion, ok := b.authority.(benefitCompletion); ok {
		if err = completion.CompleteBenefit(ctx, tx, request, right, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
