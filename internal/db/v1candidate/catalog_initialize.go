package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

// CatalogInitialization creates a single unpublished initial policy and offer.
// Publication remains a separate operation with a fresh inbound safety check.
type CatalogInitialization struct {
	ID     string                     `json:"id"`
	Reason string                     `json:"reason"`
	Policy catalog.ServerPolicy       `json:"policy"`
	Offer  catalog.ServerOffer        `json:"offer"`
	Bypass []orderdraft.BypassPackage `json:"bypass,omitempty"`
}

func (p *CatalogPublisher) Initialize(ctx context.Context, c CatalogInitialization) error {
	if p == nil || !validCatalogID(c.ID) || !safeEvidenceRef.MatchString(c.Reason) || c.Policy.Revision != 1 || c.Offer.Revision != 1 || c.Offer.SaleState != "draft" || len(c.Bypass) > 32 {
		return ErrPaidPublication
	}
	policy, err := catalog.NewPolicy(c.Policy)
	if err != nil {
		return err
	}
	proposed := c.Offer
	proposed.SaleState = "available"
	offer, err := catalog.NewOffer(policy, proposed)
	if err != nil {
		return err
	}
	terms, err := offer.Select()
	if err != nil {
		return err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	safety, err := p.safety(ctx, tx)
	if err != nil {
		return err
	}
	if err = validatePaidPublication(terms, safety, 0); err != nil {
		return err
	}
	packages := make([]orderdraft.BypassPackage, 0, len(c.Bypass))
	seen := map[string]bool{}
	for _, item := range c.Bypass {
		if item.Revision != 1 || item.PSPMinimumMinor < safety.MinimumMinor || seen[item.ID] {
			return ErrPaidPublication
		}
		quote, err := orderdraft.BypassFromServer(item, safety.Limits)
		if err != nil {
			return err
		}
		seen[item.ID] = true
		packages = append(packages, *quote.Snapshot().Bypass)
	}
	var previous []byte
	var by, reason, action string
	err = tx.QueryRowContext(ctx, `SELECT actor,reason,action,safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&by, &reason, &action, &previous)
	if err == nil {
		var saved CatalogInitialization
		if by != actor.FromContext(ctx).ID || reason != c.Reason || action != "catalog_initialized" || json.Unmarshal(previous, &saved) != nil {
			return ErrResolutionConflict
		}
		old, _ := json.Marshal(saved)
		current, _ := json.Marshal(c)
		if string(old) != string(current) {
			return ErrResolutionConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	groups, _ := json.Marshal(map[string]any{"squad_uuids": policy.Snapshot().SquadUUIDs})
	rate, _ := json.Marshal(map[string]any{"rate_minor": c.Offer.SeatRateMinor, "basis_seconds": c.Offer.RateBasisSeconds, "psp_minimum_minor": c.Offer.PSPMinimumMinor, "rounding_policy": c.Offer.Rounding})
	if _, err = tx.ExecContext(ctx, `INSERT INTO product_policy(id,singleton,revision,included_devices,ordinary_policy) VALUES($1,true,1,3,$2)`, c.Policy.ID, string(groups)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tariffs(id,policy_id,duration_days,base_price_minor,included_devices,extra_seat_rate,currency,sale_state,revision) VALUES($1,$2,$3,$4,3,$5,'RUB','draft',1)`, c.Offer.ID, c.Policy.ID, c.Offer.DurationDays, c.Offer.BaseMinor, string(rate)); err != nil {
		return err
	}
	for _, item := range packages {
		groups, _ := json.Marshal(item.SquadUUIDs)
		if _, err = tx.ExecContext(ctx, `INSERT INTO bypass_packages(id,bytes,price_minor,currency,sale_state,revision,rounding_policy,psp_minimum_minor,squad_uuids) VALUES($1,$2,$3,$4,'draft',1,$5,$6,$7)`, item.ID, item.Bytes, item.PriceMinor, item.Currency, item.Rounding, item.PSPMinimumMinor, string(groups)); err != nil {
			return err
		}
	}
	raw, _ := json.Marshal(c)
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,'catalog_initialized',$4,$5)`, c.ID, actor.FromContext(ctx).ID, c.Reason, string(raw), p.now().UTC()); err != nil {
		return err
	}
	return tx.Commit()
}
