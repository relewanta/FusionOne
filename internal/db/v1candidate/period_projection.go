package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"time"

	"remnawave-fusion/internal/domain/entitlement"
)

// ConfirmActivation consumes a trusted terminal receipt, not a Panel API result.
// Compensation changes final targets; the old receipt cannot acknowledge them.
// Verifier implementations must validate existing evidence locally, without a
// remote round trip while holding this account transaction.
func (a *PeriodAllocator) ConfirmActivation(ctx context.Context, b ActivationBoundary) (PeriodTerms, error) {
	if a.activation == nil {
		return PeriodTerms{}, ErrActivationProof
	}
	tx, state, revision, now, err := a.begin(ctx, b.OwnerID)
	if err != nil {
		return PeriodTerms{}, err
	}
	defer tx.Rollback()
	stored, err := loadPeriods(ctx, tx, b.OwnerID)
	if err != nil {
		return PeriodTerms{}, err
	}
	var current *PeriodTerms
	for _, p := range stored {
		if p.ID == b.PeriodID {
			copy := p
			current = &copy
		}
	}
	if current == nil || b.AccountRevision != revision || state != "enabled" || current.State == "cancelled" || b.AnchorVersion != current.AnchorVersion || b.PolicyHash != current.PolicyHash || !b.Start.Equal(current.Period.Start) || !b.End.Equal(current.Period.End) || b.ConfirmedAt.IsZero() || b.ConfirmedAt.Before(b.Start) || b.ConfirmedAt.After(now) || b.ConfirmedAt.Nanosecond()%1000 != 0 {
		return PeriodTerms{}, ErrActivationProof
	}
	targetCap := current.Period.Devices
	if !current.Period.AppliedAt.IsZero() {
		ledger, err := allocationLedger(ctx, tx, b.OwnerID, now, stored)
		if err != nil {
			return PeriodTerms{}, err
		}
		targetCap = ledger.CapAt(now)
		if ledger.CapAt(b.ConfirmedAt) != targetCap {
			return PeriodTerms{}, ErrActivationProof
		}
	}
	if b.Devices != targetCap {
		return PeriodTerms{}, ErrActivationProof
	}
	if err = a.activation.VerifyActivation(ctx, b); err != nil {
		return PeriodTerms{}, err
	}
	if current.AppliedAnchorVersion == current.AnchorVersion {
		return *current, tx.Commit()
	}
	// A repeat of the first provisional receipt can neither move the source nor
	// mark a newer target applied. A new receipt must bind the CURRENT version.
	p := current.Period
	if p.Source.Kind == "paid" && p.AppliedAt.IsZero() {
		ledger, err := allocationLedger(ctx, tx, b.OwnerID, b.ConfirmedAt, stored)
		if err != nil {
			return PeriodTerms{}, err
		}
		if a.millisecondStart {
			// The timestamp remains the actual observation. Only the period's
			// start is rounded up; wait until that boundary before committing it.
			anchor := b.ConfirmedAt.Truncate(time.Millisecond)
			if !anchor.Equal(b.ConfirmedAt) {
				anchor = anchor.Add(time.Millisecond)
			}
			if anchor.After(now) {
				return PeriodTerms{}, ErrActivationProof
			}
			ledger.EnableMillisecondStart()
		}
		result := ledger.ConfirmActivation(p.Source.Key())
		if result.Code != "applied" {
			return PeriodTerms{}, ErrAllocationResolution
		}
		view := ledger.View()
		var compensation *entitlement.Compensation
		for _, c := range view.Compensations {
			if c.SourceRef == p.Source.Key() {
				v := c
				compensation = &v
			}
		}
		// Never gift duration to any independently purchased addon in the shifted
		// tail. Such mixed activation needs an explicit reconciliation policy.
		if compensation != nil && compensation.DeltaNS != 0 {
			var addons int
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM device_extensions e JOIN access_periods p ON p.id=e.period_id WHERE e.user_id=$1 AND e.state='active' AND p.starts_at >= $2`, b.OwnerID, p.Start).Scan(&addons)
			if err != nil {
				return PeriodTerms{}, err
			}
			if addons != 0 {
				return PeriodTerms{}, ErrAllocationResolution
			}
			if _, err = tx.ExecContext(ctx, `SET CONSTRAINTS ALL DEFERRED`); err != nil {
				return PeriodTerms{}, err
			}
		}
		for _, updated := range view.Periods {
			old := findSource(stored, updated.Source)
			if old == nil {
				return PeriodTerms{}, ErrAllocationResolution
			}
			changed := !old.Period.Start.Equal(updated.Start) || !old.Period.End.Equal(updated.End)
			if !changed && old.ID != current.ID {
				continue
			}
			version := old.AnchorVersion
			if changed {
				version++
			}
			var confirmed any
			if !updated.AppliedAt.IsZero() {
				confirmed = updated.AppliedAt
			}
			_, err = tx.ExecContext(ctx, `UPDATE access_periods SET starts_at=$2,ends_at=$3,needs_activation_anchor=$4,activation_confirmed_at=$5,anchor_version=$6,revision=revision+1 WHERE id=$1`, old.ID, updated.Start, updated.End, updated.NeedsAnchor, confirmed, version)
			if err != nil {
				return PeriodTerms{}, err
			}
		}
		if compensation != nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO activation_compensations(period_id,source_order,anchor_version,delay_microseconds,applied_at) VALUES($1,$2,$3,$4,$5)`, current.ID, p.Source.OrderID, current.AnchorVersion, compensation.DeltaNS/1000, compensation.AppliedAt)
			if err != nil {
				return PeriodTerms{}, err
			}
		}
	} else if p.AppliedAt.IsZero() {
		if _, err = tx.ExecContext(ctx, `UPDATE access_periods SET activation_confirmed_at=$2,revision=revision+1 WHERE id=$1`, current.ID, b.ConfirmedAt.UTC()); err != nil {
			return PeriodTerms{}, err
		}
	}
	// This receipt applied only the version it actually attests, even when the
	// first anchor just generated a newer final target in the same transaction.
	if _, err = tx.ExecContext(ctx, `UPDATE access_periods SET applied_anchor_version=$2 WHERE id=$1`, current.ID, b.AnchorVersion); err != nil {
		return PeriodTerms{}, err
	}
	if b.AnchorVersion == current.AnchorVersion {
		if _, err = tx.ExecContext(ctx, `UPDATE orders o SET status='fulfilled',allowed_actions=ARRAY['view'] FROM device_extensions e WHERE e.source_order=o.id AND e.user_id=$2 AND e.period_id=$1 AND e.state='active' AND e.starts_at<=$3 AND $3<e.ends_at AND o.status='access_pending' AND EXISTS(SELECT 1 FROM access_periods p WHERE p.id=e.period_id AND p.anchor_version=p.applied_anchor_version)`, current.ID, b.OwnerID, b.ConfirmedAt); err != nil {
			return PeriodTerms{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs j SET state='applied',updated_at=$3 FROM device_extensions e WHERE e.source_order=j.order_id AND e.user_id=$2 AND e.period_id=$1 AND e.state='active' AND e.starts_at<=$3 AND $3<e.ends_at AND j.state='allocated' AND EXISTS(SELECT 1 FROM access_periods p WHERE p.id=e.period_id AND p.anchor_version=p.applied_anchor_version)`, current.ID, b.OwnerID, b.ConfirmedAt); err != nil {
			return PeriodTerms{}, err
		}
	}
	final, err := scanPeriod(tx.QueryRowContext(ctx, periodSelect+` WHERE p.id=$1`, current.ID))
	if err != nil {
		return PeriodTerms{}, err
	}
	if _, err = a.refresh(ctx, tx, b.OwnerID, state, now); err != nil {
		return PeriodTerms{}, err
	}
	return final, tx.Commit()
}
func (a *PeriodAllocator) ReadTerms(ctx context.Context, owner string) (EntitlementTerms, error) {
	tx, state, _, now, err := a.begin(ctx, owner)
	if err != nil {
		return EntitlementTerms{}, err
	}
	defer tx.Rollback()
	v, err := a.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}
func (a *PeriodAllocator) refresh(ctx context.Context, tx *sql.Tx, owner, state string, now time.Time) (EntitlementTerms, error) {
	return a.refreshCore(ctx, tx, owner, state, now, true)
}
func (a *PeriodAllocator) refreshCore(ctx context.Context, tx *sql.Tx, owner, state string, now time.Time, applyDevices bool) (EntitlementTerms, error) {
	originDue := now
	var previous sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT next_transition_at FROM account_entitlement_projection WHERE user_id=$1 FOR UPDATE`, owner).Scan(&previous); err != nil && err != sql.ErrNoRows {
		return EntitlementTerms{}, err
	}
	if previous.Valid && !previous.Time.After(now) {
		originDue = previous.Time.UTC()
	}

	periods, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return EntitlementTerms{}, err
	}
	v := EntitlementTerms{AccountState: state}
	if err = tx.QueryRowContext(ctx, `SELECT revision FROM users WHERE id=$1`, owner).Scan(&v.AccountRevision); err != nil {
		return v, err
	}
	transition := func(t time.Time) {
		if t.After(now) && (v.NextTransition == nil || t.Before(*v.NextTransition)) {
			t = t.UTC()
			v.NextTransition = &t
		}
	}
	for _, stored := range periods {
		p := stored
		if p.State == "cancelled" {
			continue
		}
		s := p.Period
		derived := "completed"
		if s.End.After(now) {
			if s.Start.After(now) {
				derived = "future"
			} else if p.AppliedAnchorVersion == p.AnchorVersion {
				derived = "active"
			} else {
				derived = "pending_activation"
			}
		}
		if derived != p.State {
			if _, err = tx.ExecContext(ctx, `UPDATE access_periods SET state=$2 WHERE id=$1`, p.ID, derived); err != nil {
				return v, err
			}
			p.State = derived
		}
		if !now.Before(s.Start) && now.Before(s.End) {
			if v.Current != nil {
				return v, ErrAllocationResolution
			}
			copy := p
			v.Current = &copy
		}
		if s.Start.After(now) {
			if v.Next == nil {
				copy := p
				v.Next = &copy
			}
			if s.Source.Kind == "paid" && v.NextPaid == nil {
				copy := p
				v.NextPaid = &copy
			}
		}
		transition(s.Start)
		transition(s.End)
		if s.Source.Kind == "paid" && derived != "completed" {
			status := "purchased_scheduled"
			job := status
			if derived != "future" {
				status = "access_pending"
				job = "allocated"
				if derived == "active" {
					status = "fulfilled"
					job = "applied"
				}
			}
			// Money/refund resolution wins; refreshing derived rights never downgrades it.
			var previousStatus string
			if err = tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=$1 AND user_id=$2 FOR UPDATE`, s.Source.OrderID, owner).Scan(&previousStatus); err != nil {
				return v, err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE orders SET status=$2 WHERE id=$1 AND status IN ('access_pending','purchased_scheduled')`, s.Source.OrderID, status); err != nil {
				return v, err
			}
			if status == "fulfilled" && previousStatus != "fulfilled" && (previousStatus == "access_pending" || previousStatus == "purchased_scheduled") {
				if err = queuePaidActivationNotification(ctx, tx, s.Source.OrderID, owner, s.End); err != nil {
					return v, err
				}
			}
			if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state=$2,updated_at=$3 WHERE order_id=$1 AND state IN ('allocated','purchased_scheduled')`, s.Source.OrderID, job, now); err != nil {
				return v, err
			}
		}
	}
	if v.Current != nil {
		// Domain cap calculation applies ONLY bounded addons of this same right.
		ledger, err := allocationLedger(ctx, tx, owner, now, periods)
		if err != nil {
			return v, err
		}
		v.Devices = ledger.CapAt(now)
		t := v.Current.Period.End
		v.Expiry = &t
	}
	rows, err := tx.QueryContext(ctx, `SELECT period_id,starts_at,ends_at FROM device_extensions WHERE user_id=$1 AND state='active'`, owner)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var start, end time.Time
		var periodID string
		if err = rows.Scan(&periodID, &start, &end); err != nil {
			rows.Close()
			return v, err
		}
		transition(start)
		transition(end)
		if v.Current != nil && periodID == v.Current.ID && !start.After(now) && end.After(now) && v.Expiry != nil && end.Before(*v.Expiry) {
			until := end.UTC()
			v.Expiry = &until
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	if state != "enabled" {
		v.Devices = 0
		v.Expiry = nil
	}
	projectRenewalExpiry(&v, periods)
	// Keep the current period and its enforcement boundary in the account fence.
	// The ordinary native projection separately hashes the extended target.
	var target any
	if v.Current != nil {
		p := v.Current
		target = struct {
			ID, Policy, State string
			Anchor, Devices   int64
			Start, End        time.Time
			Expiry            *time.Time
		}{p.ID, p.PolicyHash, state, p.AnchorVersion, v.Devices, p.Period.Start, p.Period.End, v.Expiry}
	}
	raw, _ := json.Marshal(struct {
		State    string
		Revision int64
		Target   any
	}{state, v.AccountRevision, target})
	h := sha256.Sum256(raw)
	digest := hex.EncodeToString(h[:])
	err = tx.QueryRowContext(ctx, `INSERT INTO account_entitlement_projection(user_id,next_transition_at,due_at,last_effective_hash,generation,expiry_at,devices) VALUES($1,$2,$2,$3,1,$4,$5) ON CONFLICT(user_id) DO UPDATE SET next_transition_at=EXCLUDED.next_transition_at,due_at=EXCLUDED.due_at,last_effective_hash=EXCLUDED.last_effective_hash,generation=account_entitlement_projection.generation+CASE WHEN account_entitlement_projection.last_effective_hash=EXCLUDED.last_effective_hash THEN 0 ELSE 1 END,expiry_at=EXCLUDED.expiry_at,devices=EXCLUDED.devices RETURNING generation`, owner, v.NextTransition, digest, v.Expiry, v.Devices).Scan(&v.Generation)
	if err == nil {
		if applyDevices && a.devices != nil {
			_, deviceErr := a.devices.reconcileDeviceLimitTx(ctx, tx, owner, v, now)
			if deviceErr != nil && !errors.Is(deviceErr, ErrDeviceRegistry) && !errors.Is(deviceErr, ErrDeviceAdmission) {
				return v, deviceErr
			}
		}
		err = a.enqueueVPNDesired(ctx, tx, owner, v, now, originDue)
	}
	return v, err
}

// Consecutive paid renewals extend the purchased term. Remnawave can carry
// the current settings through those renewals only while routing and device
// limits match and there is no earlier enforcement boundary.
func projectRenewalExpiry(terms *EntitlementTerms, periods []PeriodTerms) {
	terms.ordinaryExpiry = terms.Expiry
	if terms.Expiry == nil || terms.Current == nil {
		return
	}
	current := terms.Current
	paidThrough := current.Period.End
	ordinaryThrough := *terms.Expiry
	if current.Period.Source.Kind == "paid" && current.AppliedAnchorVersion == current.AnchorVersion {
		policy := current.Policy.Hash()
		for _, next := range periods {
			p := next.Period
			if next.State == "cancelled" || p.Source.Kind != "paid" || !p.Start.Equal(paidThrough) {
				continue
			}
			paidThrough = p.End
			if p.Start.Equal(ordinaryThrough) && !p.NeedsAnchor && p.Devices == terms.Devices && next.Policy.Hash() == policy {
				ordinaryThrough = p.End
				terms.coveredRenewals = append(terms.coveredRenewals, next)
			}
		}
	}
	terms.SubscriptionExpiry = &paidThrough
	terms.ordinaryExpiry = &ordinaryThrough
}

// queuePaidActivationNotification is called in the same account transaction as
// the first paid-order transition to fulfilled. A unique order key makes replay
// safe, and the selected scenario distinguishes an initial purchase from a renewal.
func queuePaidActivationNotification(ctx context.Context, tx *sql.Tx, orderID, owner string, expiry time.Time) error {
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(
	 SELECT 1 FROM orders prior JOIN financial_events paid ON paid.order_id=prior.id AND paid.user_id=prior.user_id AND paid.kind='paid'
	 WHERE prior.user_id=$2 AND prior.id<>$1 AND prior.kind='ordinary_period' AND prior.status='fulfilled'
	) THEN 'purchase_renewal' ELSE 'purchase_first' END FROM orders current
	 JOIN financial_events paid ON paid.order_id=current.id AND paid.user_id=current.user_id AND paid.kind='paid'
	 WHERE current.id=$1 AND current.user_id=$2 AND current.kind='ordinary_period'`, orderID, owner).Scan(&kind)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_outbox(event_key,user_id,body,kind,payload)
	 VALUES('r1-payment:'||$1,$2,'',$3,jsonb_build_object('expiry',$4::timestamptz)) ON CONFLICT(event_key) DO NOTHING`, orderID, owner, kind, expiry.UTC())
	return err
}

// ReconcileEntitlement derives only from sourced rights and enqueues through
// the canonical queue. A successful refresh is not a native acknowledgement.
func (a *PeriodAllocator) ReconcileEntitlement(ctx context.Context, owner uuid.UUID) error {
	if owner == uuid.Nil {
		return ErrAllocationResolution
	}
	_, err := a.ReadTerms(ctx, owner.String())
	return err
}
