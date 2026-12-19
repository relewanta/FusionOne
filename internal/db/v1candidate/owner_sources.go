package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
)

var ErrSourcePreview = errors.New("source_adjustment_preview_required")
var ErrSourcePaid = errors.New("paid_source_requires_resolution")
var ErrSourceDevices = errors.New("paid_device_allocation_required")

type OwnerSourceCommand struct {
	ID, OwnerID, PeriodID, Reason string
	Days, ExpectedAccountRevision int64
}

// Trusted LOCAL verifier of current role/session/consent/scope/budget, using
// this same transaction. No remote I/O and no client permission flags.
type OwnerSourceAuthority interface {
	AuthorizeOwnerSource(context.Context, *sql.Tx, actor.Principal, OwnerSourceCommand, catalog.ServerPolicy) error
}
type OwnerSources struct {
	a          *PeriodAllocator
	authority  OwnerSourceAuthority
	previewTTL time.Duration
}
type SourcePreview struct {
	command         OwnerSourceCommand
	actor           string
	periodRevision  int64
	oldEnd, expires time.Time
	domain          entitlement.Preview
}

func (p SourcePreview) NewEnd() time.Time { return p.domain.NewEnd() }
func (p SourcePreview) String() string    { return "[private source preview]" }
func (p SourcePreview) GoString() string  { return p.String() }
func NewOwnerSources(a *PeriodAllocator, authority OwnerSourceAuthority, ttl time.Duration) (*OwnerSources, error) {
	if a == nil || ttl <= 0 || ttl > 5*time.Minute || ttl%time.Microsecond != 0 {
		return nil, ErrSourcePreview
	}
	return &OwnerSources{a, authority, ttl}, nil
}
func (s *OwnerSources) authorize(ctx context.Context, tx *sql.Tx, c OwnerSourceCommand, revision int64, policy catalog.ServerPolicy) error {
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return actor.ErrForbidden
	}
	if revision != c.ExpectedAccountRevision {
		return ErrAllocationResolution
	}
	return s.authority.AuthorizeOwnerSource(ctx, tx, p, c, policy)
}
func ownerSourceValid(c OwnerSourceCommand) bool {
	return validCatalogID(c.ID) && validCatalogID(c.OwnerID) && safeEvidenceRef.MatchString(c.Reason) && c.ExpectedAccountRevision > 0
}
func (s *OwnerSources) Grant(ctx context.Context, c OwnerSourceCommand, policy catalog.ServerPolicy) (PeriodTerms, error) {
	return s.grant(ctx, c, &policy)
}

// GrantConfigured reads current server policy (or the original replay snapshot)
// under the same global-policy/account transaction as grant and audit.
func (s *OwnerSources) GrantConfigured(ctx context.Context, c OwnerSourceCommand) (PeriodTerms, error) {
	return s.grant(ctx, c, nil)
}
func (s *OwnerSources) grant(ctx context.Context, c OwnerSourceCommand, supplied *catalog.ServerPolicy) (PeriodTerms, error) {
	if !ownerSourceValid(c) || c.PeriodID != "" || c.Days <= 0 {
		return PeriodTerms{}, ErrSourcePreview
	}
	tx, state, revision, now, err := s.a.beginWithFence(ctx, c.OwnerID, true)
	if err != nil {
		return PeriodTerms{}, err
	}
	defer tx.Rollback()
	var policy catalog.ServerPolicy
	if supplied != nil {
		policy = *supplied
	} else {
		stored, e := loadPeriods(ctx, tx, c.OwnerID)
		if e != nil {
			return PeriodTerms{}, e
		}
		source := entitlement.Source{Kind: "operator", Ref: c.OwnerID + ":" + c.ID}
		if old := findSource(stored, source); old != nil {
			policy = old.Policy.Snapshot()
		} else {
			config, e := readBenefitConfiguration(ctx, tx)
			if e != nil {
				return PeriodTerms{}, e
			}
			policy = config.Policy
		}
	}
	p, err := catalog.NewPolicy(policy)
	if err != nil {
		return PeriodTerms{}, err
	}
	if err = s.authorize(ctx, tx, c, revision, p.Snapshot()); err != nil {
		return PeriodTerms{}, err
	}
	if err = requireSafePolicy(ctx, tx, p.Hash(), now); err != nil {
		return PeriodTerms{}, err
	}
	source := entitlement.Source{Kind: "operator", Ref: c.OwnerID + ":" + c.ID, Actor: actor.FromContext(ctx).ID, Reason: c.Reason}
	right, err := s.a.grantNonpaidTx(ctx, tx, c.OwnerID, source, p, c.Days, state, revision, now)
	if err != nil {
		return right, err
	}
	var previous []byte
	var by, action string
	err = tx.QueryRowContext(ctx, `SELECT safe_diff,actor,action FROM admin_audit WHERE id=$1`, c.ID).Scan(&previous, &by, &action)
	if err == nil {
		var old struct {
			Command  OwnerSourceCommand `json:"command"`
			PeriodID string             `json:"period_id"`
		}
		if json.Unmarshal(previous, &old) != nil || old.Command != c || old.PeriodID != right.ID || by != source.Actor || action != "owner_source_granted" {
			return right, ErrSourcePreview
		}
	} else if err == sql.ErrNoRows {
		if err = refundAudit(ctx, tx, c.ID, source.Actor, c.Reason, "owner_source_granted", map[string]any{"command": c, "period_id": right.ID, "source_ref": source.Ref}, now); err != nil {
			return right, err
		}
	} else {
		return right, err
	}
	return right, tx.Commit()
}
func (s *OwnerSources) Preview(ctx context.Context, c OwnerSourceCommand) (SourcePreview, error) {
	var out SourcePreview
	if !ownerSourceValid(c) || !validCatalogID(c.PeriodID) || c.Days >= 0 || c.Days < -int64(math.MaxInt64/int64(24*time.Hour)) {
		return out, ErrSourcePreview
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	stored, err := loadPeriods(ctx, tx, c.OwnerID)
	if err != nil {
		return out, err
	}
	var target *PeriodTerms
	for i := range stored {
		if stored[i].ID == c.PeriodID {
			target = &stored[i]
		}
	}
	if target == nil || target.State == "cancelled" {
		return out, ErrSourcePreview
	}
	if err = s.authorize(ctx, tx, c, revision, target.Policy.Snapshot()); err != nil {
		return out, err
	}
	if state != "enabled" {
		return out, ErrAllocationResolution
	}
	if target.Period.Source.Kind == "paid" {
		return out, ErrSourcePaid
	}
	ledger, err := allocationLedger(ctx, tx, c.OwnerID, now, stored)
	if err != nil {
		return out, err
	}
	preview, err := ledger.PreviewShorten(c.ID, target.Period.Source.Key(), "owner", c.Reason, -c.Days*86400)
	if err != nil {
		return out, err
	}
	out = SourcePreview{c, actor.FromContext(ctx).ID, target.PeriodRevision, target.Period.End, now.Add(s.previewTTL), preview}
	return out, tx.Commit()
}
func (s *OwnerSources) Apply(ctx context.Context, p SourcePreview) (time.Time, error) {
	c := p.command
	if !ownerSourceValid(c) || !validCatalogID(c.PeriodID) || p.actor != actor.FromContext(ctx).ID {
		return time.Time{}, ErrSourcePreview
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback()
	stored, err := loadPeriods(ctx, tx, c.OwnerID)
	if err != nil {
		return time.Time{}, err
	}
	var target *PeriodTerms
	for i := range stored {
		if stored[i].ID == c.PeriodID {
			target = &stored[i]
		}
	}
	if target == nil {
		return time.Time{}, ErrSourcePreview
	}
	if err = s.authorize(ctx, tx, c, revision, target.Policy.Snapshot()); err != nil {
		return time.Time{}, err
	}
	var oldPeriod, by, reason string
	var end time.Time
	err = tx.QueryRowContext(ctx, `SELECT period_id,actor,reason,new_end FROM entitlement_adjustments WHERE command_id=$1 AND user_id=$2`, c.ID, c.OwnerID).Scan(&oldPeriod, &by, &reason, &end)
	if err == nil {
		if oldPeriod != c.PeriodID || by != p.actor || reason != c.Reason || !end.Equal(p.NewEnd()) {
			return time.Time{}, ErrSourcePreview
		}
		return end, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return time.Time{}, err
	}
	if !now.Before(p.expires) || state != "enabled" || target.State == "cancelled" || target.PeriodRevision != p.periodRevision || !target.Period.End.Equal(p.oldEnd) {
		return time.Time{}, ErrSourcePreview
	}
	if target.Period.Source.Kind == "paid" {
		return time.Time{}, ErrSourcePaid
	}
	ledger, err := allocationLedger(ctx, tx, c.OwnerID, now, stored)
	if err != nil {
		return time.Time{}, err
	}
	result := ledger.ApplyAdjustment(p.domain)
	if result.Code != "adjusted" {
		return time.Time{}, ErrSourcePreview
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO entitlement_adjustments(command_id,period_id,user_id,old_end,new_end,as_of,expected_revision,actor,reason,applied_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$6)`, c.ID, c.PeriodID, c.OwnerID, p.oldEnd, p.NewEnd(), now, p.periodRevision, p.actor, c.Reason)
	if err != nil {
		return time.Time{}, err
	}
	if _, err = s.a.refresh(ctx, tx, c.OwnerID, state, now); err != nil {
		return time.Time{}, err
	}
	if err = refundAudit(ctx, tx, c.ID, p.actor, c.Reason, "owner_source_shortened", map[string]any{"command": c, "old_end": p.oldEnd, "new_end": p.NewEnd()}, now); err != nil {
		return time.Time{}, err
	}
	return p.NewEnd(), tx.Commit()
}

// Compatibility check for the future owner adapter: canonical paid allocations
// are the authority, not a writable users.devices_count or a client override.
// A lower paid cap also needs its addressed resolution; no silent rights loss.
func (s *OwnerSources) CheckDevices(ctx context.Context, c OwnerSourceCommand, devices int64) (EntitlementTerms, error) {
	if !ownerSourceValid(c) || c.PeriodID != "" || c.Days != 0 {
		return EntitlementTerms{}, ErrSourceDevices
	}
	tx, state, revision, now, err := s.a.begin(ctx, c.OwnerID)
	if err != nil {
		return EntitlementTerms{}, err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, c, revision, catalog.ServerPolicy{}); err != nil {
		return EntitlementTerms{}, err
	}
	terms, err := s.a.refresh(ctx, tx, c.OwnerID, state, now)
	if err != nil {
		return terms, err
	}
	if devices <= 0 || devices != terms.Devices {
		return terms, ErrSourceDevices
	}
	return terms, tx.Commit()
}
