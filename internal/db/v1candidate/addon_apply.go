package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
)

type AddonAllocation struct {
	ID, OrderID, OwnerID, PeriodID, State string
	Quantity                              int64
	Start, End                            time.Time
}

func scanAddon(row catalogScanner) (AddonAllocation, error) {
	var r AddonAllocation
	err := row.Scan(&r.ID, &r.OrderID, &r.OwnerID, &r.PeriodID, &r.Quantity, &r.Start, &r.End, &r.State)
	r.Start = r.Start.UTC()
	r.End = r.End.UTC()
	return r, err
}

const addonSelect = `SELECT id,source_order,user_id,period_id,quantity,starts_at,ends_at,state FROM device_extensions`

// ApplyAddon consumes T024's verified paid source. It never creates a period,
// retries a financial transaction, changes historical terms or lifts a ban.
func (a *PeriodAllocator) ApplyAddon(ctx context.Context, order, owner string) (AddonAllocation, error) {
	return a.applyAddon(ctx, order, owner, nil)
}

func (a *PeriodAllocator) applyAddon(ctx context.Context, order, owner string, guard func(*sql.Tx, time.Time) error) (AddonAllocation, error) {
	if !validCatalogID(order) {
		return AddonAllocation{}, orderdraft.ErrInvalid
	}
	tx, state, revision, now, err := a.begin(ctx, owner)
	if err != nil {
		return AddonAllocation{}, err
	}
	defer tx.Rollback()
	if guard != nil {
		if err = guard(tx, now); err != nil {
			return AddonAllocation{}, err
		}
	}
	existing, err := scanAddon(tx.QueryRowContext(ctx, addonSelect+` WHERE source_order=$1 AND user_id=$2`, order, owner))
	if err == nil {
		return existing, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return AddonAllocation{}, err
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, order, owner))
	if err != nil {
		return AddonAllocation{}, err
	}
	q := d.Quote.Snapshot()
	b := q.Addon
	if q.Kind != "device_extension" || b == nil || b.OwnerID != owner {
		return AddonAllocation{}, orderdraft.ErrInvalid
	}
	var event, job, kind, currency string
	var amount int64
	var paid, confirmed sql.NullTime
	var received, attemptCreated time.Time
	err = tx.QueryRowContext(ctx, `SELECT f.id,j.state,f.kind,f.amount_minor,f.currency,f.paid_at,f.received_at,f.payment_confirmed_at,p.created_at FROM fulfillment_jobs j JOIN financial_events f ON f.id=j.paid_event_id AND f.order_id=j.order_id AND f.user_id=j.user_id JOIN payment_attempts p ON p.id=f.attempt_id AND p.order_id=f.order_id AND p.user_id=f.user_id WHERE j.order_id=$1 AND j.user_id=$2 FOR UPDATE OF j`, order, owner).Scan(&event, &job, &kind, &amount, &currency, &paid, &received, &confirmed, &attemptCreated)
	if err != nil {
		return AddonAllocation{}, err
	}
	resolve := func(code string) (AddonAllocation, error) {
		// Existing append-only audit is the durable case. Stable ID makes replay
		// retain its first reason; no new table or automatic real refund is needed.
		id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("addon_resolution/"+order)).String()
		safe, _ := json.Marshal(map[string]any{"order_id": order, "paid_event_id": event, "period_id": b.PeriodID, "snapshot_hash": d.Quote.Hash(), "code": code, "amount_minor": amount})
		_, e := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'system:entitlement',$2,'addon_resolution',$3,$4) ON CONFLICT(id) DO NOTHING`, id, code, string(safe), now)
		if e != nil {
			return AddonAllocation{}, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='resolution_required',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, order, now); e != nil {
			return AddonAllocation{}, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view','resolve','refund_request'] WHERE id=$1 AND status NOT IN ('refunded','fulfilled')`, order); e != nil {
			return AddonAllocation{}, e
		}
		if e = tx.Commit(); e != nil {
			return AddonAllocation{}, e
		}
		return AddonAllocation{}, ErrAllocationResolution
	}
	if job == "resolution_required" {
		return resolve("source_requires_resolution")
	}
	if kind != "paid" || currency != "RUB" || amount != q.AmountMinor || state != "enabled" || revision != d.AccountRevision || job != "pending" || d.Status != "paid" {
		return resolve("paid_source_or_account_changed")
	}
	if now.Before(b.QuotedAt) || !now.Before(b.ValidUntil) || !entitlement.PaymentWithin(paid.Time, confirmed.Time, attemptCreated, b.QuotedAt, b.ValidUntil) {
		return resolve("quote_expired")
	}
	stored, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return AddonAllocation{}, err
	}
	var current *PeriodTerms
	for _, p := range stored {
		if p.ID == b.PeriodID && p.State != "cancelled" && !now.Before(p.Period.Start) && now.Before(p.Period.End) {
			v := p
			current = &v
		}
	}
	if current == nil || current.Quote == nil || current.Period.Source.Kind != "paid" || current.Period.Source.OrderID != b.SourceOrderID || current.PeriodRevision != b.PeriodRevision || current.AnchorVersion != b.AnchorVersion || current.AppliedAnchorVersion != b.AnchorVersion || !current.Period.End.Equal(b.PeriodEnd) || current.Quote.Snapshot().TermsHash != q.TermsHash {
		return resolve("saved_period_changed")
	}
	ledger, err := allocationLedger(ctx, tx, owner, now, stored)
	if err != nil {
		return AddonAllocation{}, err
	}
	base := ledger.CapAt(now)
	if base != b.BaseLimit || base > q.DeviceMaximum-q.Units {
		return resolve("base_limit_or_cap_changed")
	}
	terms, err := catalog.RestoreOwned(q.Terms, q.TermsHash)
	if err != nil {
		return AddonAllocation{}, err
	}
	bt, err := terms.BillingTerms()
	if err != nil {
		return AddonAllocation{}, err
	}
	calc, err := billing.AmountForDuration(bt, 0, q.Units, b.PeriodEnd.Sub(b.QuotedAt))
	if err != nil {
		return AddonAllocation{}, err
	}
	contract, err := entitlement.RestoreAddonQuoteFromServer(entitlement.AddonQuoteSnapshot{AccountID: owner, OrderID: order, PeriodRef: current.Period.Source.Key(), Revision: 0, Quantity: q.Units, OriginalCap: b.BaseLimit, CreatedAt: b.QuotedAt, ValidUntil: b.ValidUntil, PeriodEnd: b.PeriodEnd, Terms: bt.Snapshot(), Calculation: calc})
	if err != nil {
		return AddonAllocation{}, err
	}
	result := ledger.ApplyAddon(contract, entitlement.Payment{ID: event, OrderID: order, AccountID: owner, Currency: currency, AmountMinor: amount, PaidAt: paid.Time, ConfirmedAt: confirmed.Time, AttemptCreatedAt: attemptCreated, ReceivedAt: received, Verified: true})
	if result.Code != "granted" {
		code := result.Reason
		if code == "" {
			code = result.Code
		}
		return resolve(code)
	}
	id := uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO device_extensions(id,source_order,user_id,period_id,quantity,starts_at,ends_at,revision,state) VALUES($1,$2,$3,$4,$5,$6,$7,1,'active')`, id, order, owner, current.ID, q.Units, result.Start, result.End)
	if err != nil {
		return AddonAllocation{}, err
	}
	// A different full cap is a NEW target; old terminal proof cannot acknowledge
	// it. Ordinary source fulfillment remains history while the addon is pending.
	if _, err = tx.ExecContext(ctx, `UPDATE access_periods SET revision=revision+1,anchor_version=anchor_version+1 WHERE id=$1`, current.ID); err != nil {
		return AddonAllocation{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE orders SET status='access_pending',allowed_actions=ARRAY['view','refresh'] WHERE id=$1`, order); err != nil {
		return AddonAllocation{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='allocated',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, order, now); err != nil {
		return AddonAllocation{}, err
	}
	if _, err = a.refresh(ctx, tx, owner, state, now); err != nil {
		return AddonAllocation{}, err
	}
	r, err := scanAddon(tx.QueryRowContext(ctx, addonSelect+` WHERE id=$1`, id))
	if err != nil {
		return AddonAllocation{}, err
	}
	return r, tx.Commit()
}
