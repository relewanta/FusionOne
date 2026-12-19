package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/billing"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrPaidPublication = errors.New("paid_offer_not_executable")
var ErrPaidDeviceSelection = errors.New("paid_device_selection_required")

type PublicationSafety struct {
	Currency                   string
	Limits                     orderdraft.Limits
	MinimumKnown, TrialKnown   bool
	MinimumMinor, TrialDevices int64
}
type CatalogPublicationCommand struct {
	ID, OfferID, Reason string
	ExpectedRevision    int64
}
type DiscountPublicationCommand struct {
	ID, Code, Reason string
	Percent, MaxUses int64
	TariffIDs        []string
	OnlyNew          bool
}
type PublicationAuthority interface {
	AuthorizePublication(context.Context, *sql.Tx, actor.Principal, time.Time) (PublicationSafety, error)
}
type CatalogPublisher struct {
	db        *sql.DB
	now       func() time.Time
	authority PublicationAuthority
}

func NewCatalogPublisher(ctx context.Context, db *sql.DB, now func() time.Time, authority PublicationAuthority) (*CatalogPublisher, error) {
	if db == nil || now == nil {
		return nil, ErrPaidPublication
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return nil, err
	}
	return &CatalogPublisher{db, now, authority}, nil
}

// No silent clamp of a trial/profile limit into a new monetary contract.
func PaidDeviceSelection(current int64, limits orderdraft.Limits) (int64, error) {
	if !limits.DeviceMaximumKnown || limits.DeviceMaximum < 3 || current < 3 || current > limits.DeviceMaximum {
		return 0, ErrPaidDeviceSelection
	}
	return current, nil
}
func (p *CatalogPublisher) safety(ctx context.Context, tx *sql.Tx) (PublicationSafety, error) {
	who := actor.FromContext(ctx)
	if who.Authorize(actor.Owner, "") != nil || p.authority == nil {
		return PublicationSafety{}, actor.ErrForbidden
	}
	s, err := p.authority.AuthorizePublication(ctx, tx, who, p.now().UTC())
	if err != nil {
		return s, err
	}
	if s.Currency != "RUB" || !s.MinimumKnown || s.MinimumMinor < 0 || !s.TrialKnown || s.TrialDevices < 0 || !s.Limits.DeviceMaximumKnown || s.Limits.DeviceMaximum < 3 || s.TrialDevices > s.Limits.DeviceMaximum || !s.Limits.PSPMaximumKnown || s.Limits.PSPMaximumMinor <= 0 || s.Limits.DeviceEvidenceRef == "" || s.Limits.PSPEvidenceRef == "" {
		return s, ErrPaidPublication
	}
	if s.TrialDevices == 0 {
		var disabled bool
		err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM benefit_configuration WHERE trial_enabled) AND NOT EXISTS(SELECT 1 FROM trial_budget_policy WHERE enabled) AND NOT EXISTS(SELECT 1 FROM benefit_trials WHERE state='pending')`).Scan(&disabled)
		if err != nil || !disabled {
			return s, ErrPaidPublication
		}
	}
	return s, nil
}
func validatePaidPublication(t catalog.OwnedTerms, s PublicationSafety, percent int64) error {
	snap := t.Snapshot()
	includedDevices := int64(t.IncludedDevices())
	if snap.SeatRateMinor <= 0 || snap.PSPMinimumMinor < s.MinimumMinor || includedDevices < 1 || includedDevices > s.Limits.DeviceMaximum {
		return ErrPaidPublication
	}
	if _, err := orderdraft.Ordinary(t, includedDevices, s.Limits); err != nil {
		return err
	}
	terms, err := t.BillingTerms()
	if err != nil {
		return err
	}
	// With nonnegative rates/factors and fixed final rounding the amount is
	// monotone in devices. Check both endpoints, not an arbitrary cap enumeration.
	for _, devices := range []int64{includedDevices, s.Limits.DeviceMaximum} {
		amount, err := billing.Amount(terms, snap.BaseMinor, devices-includedDevices, snap.DurationDays*86400)
		if percent > 0 {
			amount, err = billing.AmountDiscounted(terms, snap.BaseMinor, devices-includedDevices, snap.DurationDays*86400, percent)
		}
		if err != nil {
			return err
		}
		if amount.Decision != "ready" || amount.AmountMinor <= 0 || amount.AmountMinor < s.MinimumMinor || amount.AmountMinor > s.Limits.PSPMaximumMinor {
			return ErrPaidPublication
		}
	}
	return nil
}

// ValidateLiveOfferUpdate checks proposed terms inside the caller's write
// transaction. The caller holds the tariff row lock and the shared sales
// admission fence, so new order snapshots cannot observe a half-applied edit.
func (p *CatalogPublisher) ValidateLiveOfferUpdate(ctx context.Context, tx *sql.Tx, offerID string) error {
	if p == nil || tx == nil || !validCatalogID(offerID) {
		return ErrPaidPublication
	}
	safety, err := p.safety(ctx, tx)
	if err != nil {
		return err
	}
	offer, err := readCatalogOffer(tx.QueryRowContext(ctx, catalogSelect+` WHERE t.id=$1 AND t.sale_state='available'`, offerID))
	if err != nil {
		return err
	}
	terms, err := offer.Select()
	if err != nil {
		return err
	}
	if err = requireSafePolicy(ctx, tx, terms.Snapshot().PolicyHash, p.now()); err != nil {
		return err
	}
	return p.validateLiveOfferAndDiscounts(ctx, tx, offerID, terms, safety)
}

func (p *CatalogPublisher) validateLiveOfferAndDiscounts(ctx context.Context, tx *sql.Tx, offerID string, terms catalog.OwnedTerms, safety PublicationSafety) error {
	if err := validatePaidPublication(terms, safety, 0); err != nil {
		return errors.Join(ErrPaidPublication, err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT reward,terms FROM promo_definitions WHERE kind='discount' AND current_uses<max_uses AND (expires_at IS NULL OR expires_at>$1) AND (grant_valid_until IS NULL OR grant_valid_until>$1) UNION ALL SELECT reward,terms FROM promo_grants g WHERE kind='discount' AND state='available' AND (valid_until IS NULL OR valid_until>$1) AND NOT EXISTS(SELECT 1 FROM promo_reservations r WHERE r.grant_ref=g.ref AND r.state<>'released')`, p.now().UTC())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var percent int64
		var raw []byte
		var scope promoTerms
		if err = rows.Scan(&percent, &raw); err != nil {
			return err
		}
		if strictCatalogJSON(raw, &scope) != nil {
			return ErrPaidPublication
		}
		eligible := len(scope.TariffIDs) == 0
		for _, id := range scope.TariffIDs {
			if id == offerID {
				eligible = true
				break
			}
		}
		if eligible {
			if err = validatePaidPublication(terms, safety, percent); err != nil {
				return errors.Join(ErrPaidPublication, err)
			}
		}
	}
	return rows.Err()
}
func (p *CatalogPublisher) Publish(ctx context.Context, c CatalogPublicationCommand) error {
	if !validCatalogID(c.ID) || !validCatalogID(c.OfferID) || c.ExpectedRevision < 1 || !safeEvidenceRef.MatchString(c.Reason) {
		return ErrPaidPublication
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
	var prior []byte
	var priorActor, priorAction string
	err = tx.QueryRowContext(ctx, `SELECT safe_diff,actor,action FROM admin_audit WHERE id=$1`, c.ID).Scan(&prior, &priorActor, &priorAction)
	if err == nil {
		var saved CatalogPublicationCommand
		if priorActor != actor.FromContext(ctx).ID || priorAction != "catalog_published" || json.Unmarshal(prior, &saved) != nil || saved != c {
			return ErrResolutionConflict
		}
		return tx.Commit()
	}
	if err != sql.ErrNoRows {
		return err
	}
	var oldState string
	var revision int64
	err = tx.QueryRowContext(ctx, `SELECT sale_state,revision FROM tariffs WHERE id=$1 FOR UPDATE`, c.OfferID).Scan(&oldState, &revision)
	if err != nil {
		return err
	}
	if revision != c.ExpectedRevision || oldState == "retired" {
		return ErrSalesRevision
	}
	// Interpret the row as a proposed available offer, without exposing it first.
	query := strings.Replace(catalogSelect, "t.sale_state", "'available'", 1)
	offer, err := readCatalogOffer(tx.QueryRowContext(ctx, query+` WHERE t.id=$1`, c.OfferID))
	if err != nil {
		return err
	}
	terms, err := offer.Select()
	if err != nil {
		return err
	}
	if err = requireSafePolicy(ctx, tx, terms.Snapshot().PolicyHash, p.now()); err != nil {
		return err
	}
	if err = p.validateLiveOfferAndDiscounts(ctx, tx, c.OfferID, terms, safety); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE tariffs SET sale_state='available',revision=revision+1 WHERE id=$1`, c.OfferID)
	if err != nil {
		return err
	}
	if err = refundAudit(ctx, tx, c.ID, actor.FromContext(ctx).ID, c.Reason, "catalog_published", c, p.now()); err != nil {
		return err
	}
	return tx.Commit()
}

// Same admission checker for a new discount, before it can be redeemed. All
// values come from an authenticated owner command; PSP/device proof is separate.
func (p *CatalogPublisher) DefineDiscount(ctx context.Context, c DiscountPublicationCommand) error {
	c.TariffIDs = append([]string{}, c.TariffIDs...)
	sort.Strings(c.TariffIDs)
	c.Code = strings.ToUpper(strings.TrimSpace(c.Code))
	if !validCatalogID(c.ID) || !safeEvidenceRef.MatchString(c.Reason) || len(c.Code) < 1 || len(c.Code) > 64 || c.Percent < 1 || c.Percent > 100 || c.MaxUses < 1 {
		return ErrPaidPublication
	}
	for _, id := range c.TariffIDs {
		if !validCatalogID(id) {
			return ErrPaidPublication
		}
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
	var prior []byte
	var priorActor, priorAction string
	err = tx.QueryRowContext(ctx, `SELECT safe_diff,actor,action FROM admin_audit WHERE id=$1`, c.ID).Scan(&prior, &priorActor, &priorAction)
	if err == nil {
		var saved DiscountPublicationCommand
		if priorActor != actor.FromContext(ctx).ID || priorAction != "discount_published" || json.Unmarshal(prior, &saved) != nil || !reflect.DeepEqual(saved, c) {
			return ErrResolutionConflict
		}
		return tx.Commit()
	}
	if err != sql.ErrNoRows {
		return err
	}
	rows, err := tx.QueryContext(ctx, catalogSelect+` WHERE t.sale_state='available' AND (cardinality($1::uuid[])=0 OR t.id=ANY($1::uuid[])) ORDER BY t.id`, pq.Array(c.TariffIDs))
	if err != nil {
		return err
	}
	count := 0
	for rows.Next() {
		offer, e := readCatalogOffer(rows)
		if e != nil {
			rows.Close()
			return e
		}
		terms, e := offer.Select()
		if e != nil {
			rows.Close()
			return e
		}
		if e = validatePaidPublication(terms, safety, c.Percent); e != nil {
			rows.Close()
			return e
		}
		count++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrPaidPublication
	}
	raw, _ := json.Marshal(promoTerms{TariffIDs: append([]string{}, c.TariffIDs...)})
	_, err = tx.ExecContext(ctx, `INSERT INTO promo_definitions(code,kind,reward,max_uses,only_new,terms) VALUES($1,'discount',$2,$3,$4,$5)`, c.Code, c.Percent, c.MaxUses, c.OnlyNew, string(raw))
	if err != nil {
		return err
	}
	if err = refundAudit(ctx, tx, c.ID, actor.FromContext(ctx).ID, c.Reason, "discount_published", c, p.now()); err != nil {
		return err
	}
	return tx.Commit()
}
