package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrPromoGrant = errors.New("promo_grant_unavailable")
var ErrPromoReserved = errors.New("promo_order_requires_resolution")

type PromoAuthority interface {
	AuthorizePromo(context.Context, *sql.Tx, actor.Principal, string, int64, string) error
}
type PromoStore struct {
	drafts    *DraftStore
	a         *PeriodAllocator
	authority PromoAuthority
}
type promoTerms struct {
	TariffIDs []string              `json:"tariff_ids"`
	DayPolicy *catalog.ServerPolicy `json:"day_policy,omitempty"`
}
type PromoGrant struct {
	Ref, OwnerID, Kind, State, PeriodID string
	Reward                              int64
}

func NewPromoStore(d *DraftStore, a *PeriodAllocator, authority PromoAuthority) (*PromoStore, error) {
	if d == nil || a == nil || d.db != a.db || d.promos != nil {
		return nil, ErrPromoGrant
	}
	s := &PromoStore{d, a, authority}
	d.promos = s
	return s, nil
}
func (s *PromoStore) authorize(ctx context.Context, tx *sql.Tx, owner string, revision int64, code string) error {
	p := actor.FromContext(ctx)
	if s.authority == nil || (p.Authorize(actor.Self, owner) != nil && p.Authorize(actor.Owner, "") != nil) {
		return actor.ErrForbidden
	}
	return s.authority.AuthorizePromo(ctx, tx, p, owner, revision, code)
}
func readPromoGrant(row catalogScanner) (PromoGrant, error) {
	var g PromoGrant
	var period sql.NullString
	err := row.Scan(&g.Ref, &g.OwnerID, &g.Kind, &g.Reward, &g.State, &period)
	g.PeriodID = period.String
	return g, err
}

const promoGrantSelect = `SELECT ref,user_id,kind,reward,state,period_id FROM promo_grants`

func (s *PromoStore) Redeem(ctx context.Context, owner, code string) (PromoGrant, error) {
	var out PromoGrant
	code = strings.ToUpper(strings.TrimSpace(code))
	if !validCatalogID(owner) || len(code) < 1 || len(code) > 64 {
		return out, ErrPromoGrant
	}
	tx, state, revision, now, err := s.a.beginWithFence(ctx, owner, true)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, revision, code); err != nil {
		return out, err
	}
	// The allocator already holds the shared publication fence. Serving-bound
	// stores must check current legal bytes/consent and restore epoch here too,
	// before either a new grant or an idempotent redemption result is returned.
	if _, err = s.drafts.consentVersion(ctx, tx, owner); err != nil {
		return out, err
	}
	old, err := readPromoGrant(tx.QueryRowContext(ctx, promoGrantSelect+` WHERE user_id=$1 AND code=$2`, owner, code))
	if err == nil {
		return old, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return out, err
	}
	var kind string
	var reward, maxUses, uses int64
	var onlyNew bool
	var expires, grantUntil, disabled sql.NullTime
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT kind,reward,max_uses,current_uses,only_new,expires_at,grant_valid_until,terms,disabled_at FROM promo_definitions WHERE code=$1 FOR UPDATE`, code).Scan(&kind, &reward, &maxUses, &uses, &onlyNew, &expires, &grantUntil, &raw, &disabled)
	if err == sql.ErrNoRows {
		return out, ErrPromoGrant
	}
	if err != nil {
		return out, err
	}
	if state != "enabled" || disabled.Valid || uses >= maxUses || (expires.Valid && !now.Before(expires.Time)) || (grantUntil.Valid && !now.Before(grantUntil.Time)) {
		return out, ErrPromoGrant
	}
	if onlyNew {
		var prior bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE user_id=$1 AND kind='paid') OR EXISTS(SELECT 1 FROM access_periods WHERE user_id=$1 AND source_kind='trial')`, owner).Scan(&prior)
		if err != nil {
			return out, err
		}
		if prior {
			return out, ErrPromoGrant
		}
	}
	var terms promoTerms
	if strictCatalogJSON(raw, &terms) != nil {
		return out, ErrPromoGrant
	}
	for _, id := range terms.TariffIDs {
		if !validCatalogID(id) {
			return out, ErrPromoGrant
		}
	}
	ref := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-grant:"+owner+":"+code)).String()
	out = PromoGrant{Ref: ref, OwnerID: owner, Kind: kind, Reward: reward, State: "available"}
	var until, period any
	if grantUntil.Valid {
		until = grantUntil.Time.UTC()
	}
	if kind == "days" {
		if terms.DayPolicy == nil {
			return out, ErrPromoGrant
		}
		policy, e := catalog.NewPolicy(*terms.DayPolicy)
		if e != nil {
			return out, e
		}
		if e = requireSafePolicy(ctx, tx, policy.Hash(), now); e != nil {
			return out, e
		}
		source := entitlement.Source{Kind: "promo_days", Ref: ref, Actor: actor.FromContext(ctx).ID, Reason: "promo_redemption"}
		right, e := s.a.grantNonpaidTx(ctx, tx, owner, source, policy, reward, state, revision, now)
		if e != nil {
			return out, e
		}
		out.PeriodID = right.ID
		out.State = "granted"
		period = right.ID
	} else if kind != "discount" || reward < 1 || reward > 100 || terms.DayPolicy != nil {
		return out, ErrPromoGrant
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO promo_grants(ref,user_id,code,kind,reward,terms,state,revision,redeemed_at,valid_until,period_id) VALUES($1,$2,$3,$4,$5,$6,$7,1,$8,$9,$10)`, ref, owner, code, kind, reward, string(raw), out.State, now, until, period)
	if err != nil {
		return out, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE promo_definitions SET current_uses=current_uses+1 WHERE code=$1`, code)
	if err != nil {
		return out, err
	}
	if err = refundAudit(ctx, tx, ref, actor.FromContext(ctx).ID, "promo_redemption", "promo_redeemed", map[string]any{"grant_ref": ref, "owner_id": owner, "kind": kind, "period_id": out.PeriodID}, now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func discountGrantRef(b *orderdraft.DiscountBasis) string {
	if b == nil {
		return ""
	}
	return b.GrantRef
}
func (s *PromoStore) discountQuote(ctx context.Context, tx *sql.Tx, c DraftCommand, terms catalog.OwnedTerms) (orderdraft.Quote, error) {
	var reward int64
	var raw []byte
	var until sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT reward,terms,valid_until FROM promo_grants WHERE ref=$1 AND user_id=$2 AND kind='discount' AND state='available' FOR UPDATE`, c.GrantRef, c.OwnerID).Scan(&reward, &raw, &until)
	if err == sql.ErrNoRows {
		return orderdraft.Quote{}, ErrPromoGrant
	}
	if err != nil {
		return orderdraft.Quote{}, err
	}
	if until.Valid && !s.drafts.now().Before(until.Time) {
		return orderdraft.Quote{}, ErrPromoGrant
	}
	var scope promoTerms
	if strictCatalogJSON(raw, &scope) != nil {
		return orderdraft.Quote{}, ErrPromoGrant
	}
	allowed := len(scope.TariffIDs) == 0
	for _, id := range scope.TariffIDs {
		if id == c.OfferID {
			allowed = true
		}
	}
	if !allowed {
		return orderdraft.Quote{}, ErrPromoGrant
	}
	return orderdraft.DiscountedOrdinary(terms, c.Devices, s.drafts.policy.Limits, orderdraft.DiscountBasis{GrantRef: c.GrantRef, OwnerID: c.OwnerID, Percent: reward})
}
func (s *PromoStore) discountExpiry(ctx context.Context, tx *sql.Tx, ref string, until time.Time) (time.Time, error) {
	var limit sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT valid_until FROM promo_grants WHERE ref=$1`, ref).Scan(&limit)
	if err != nil {
		return until, err
	}
	if limit.Valid && limit.Time.Before(until) {
		until = limit.Time.UTC()
	}
	return until, nil
}
func (s *PromoStore) reserve(ctx context.Context, tx *sql.Tx, d Draft, grant string) error {
	var oldOrder, state string
	err := tx.QueryRowContext(ctx, `SELECT order_id,state FROM promo_reservations WHERE grant_ref=$1 AND user_id=$2 FOR UPDATE`, grant, d.OwnerID).Scan(&oldOrder, &state)
	if err == sql.ErrNoRows {
		_, err = tx.ExecContext(ctx, `INSERT INTO promo_reservations(id,grant_ref,order_id,user_id,state,revision) VALUES($1,$2,$3,$4,'reserved',1)`, uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-reservation:"+grant)).String(), grant, d.ID, d.OwnerID)
		return err
	}
	if err != nil {
		return err
	}
	if oldOrder == d.ID && state == "reserved" {
		return nil
	}
	if state != "released" {
		// Explicit checkouts can re-quote the same redeemed discount. The account
		// lock and grant state still permit exactly one paid order to consume it.
		if d.PaymentMethod != 0 && state == "reserved" {
			return nil
		}
		return ErrPromoReserved
	}
	_, err = tx.ExecContext(ctx, `UPDATE promo_reservations SET order_id=$2,state='reserved',revision=revision+1 WHERE grant_ref=$1`, grant, d.ID)
	return err
}
func promoClaimAllowed(ctx context.Context, tx *sql.Tx, order, owner string, q orderdraft.Quote) error {
	b := q.Snapshot().Discount
	if b == nil {
		return nil
	}
	if b.OwnerID != owner {
		return ErrPromoGrant
	}
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM promo_grants g JOIN promo_reservations r ON r.grant_ref=g.ref WHERE g.ref=$1 AND g.user_id=$2 AND g.kind='discount' AND g.reward=$3 AND g.state='available' AND r.user_id=g.user_id AND r.state='reserved'
    AND (r.order_id=$4 OR EXISTS (SELECT 1 FROM orders current_order
      WHERE current_order.id=$4 AND current_order.user_id=$2 AND current_order.payment_method<>0)))`, b.GrantRef, owner, b.Percent, order).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPromoReserved
	}
	return nil
}

// Called inside the existing money transaction AFTER recording the actual paid
// event. An old/incompatible reservation becomes resolution, never a rollback
// of factual money or a second consumption/benefit.
func consumePromo(ctx context.Context, tx *sql.Tx, a AttemptRecord, event string, paidAt, confirmedAt, now time.Time) (bool, error) {
	q, err := orderdraft.Restore(a.Prepared.UnverifiedServerContext().Snapshot, a.SnapshotHash)
	if err != nil {
		return false, err
	}
	b := q.Snapshot().Discount
	if b == nil {
		return true, nil
	}
	valid := promoClaimAllowed(ctx, tx, a.OrderID, a.OwnerID, q) == nil
	var until sql.NullTime
	var redeemed time.Time
	err = tx.QueryRowContext(ctx, `SELECT valid_until,redeemed_at FROM promo_grants WHERE ref=$1 AND user_id=$2`, b.GrantRef, a.OwnerID).Scan(&until, &redeemed)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	if err == sql.ErrNoRows || (!paidAt.IsZero() && until.Valid && !paidAt.Before(until.Time)) || (paidAt.IsZero() && (confirmedAt.IsZero() || a.CreatedAt.Before(redeemed) || confirmedAt.Before(a.CreatedAt) || (until.Valid && !confirmedAt.Before(until.Time)))) {
		valid = false
	}
	if !valid {
		id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-paid-case:"+event)).String()
		if err = refundAudit(ctx, tx, id, "verified_provider_poll", "promo_binding_requires_resolution", "promo_resolution", map[string]string{"event_id": event, "order_id": a.OrderID, "grant_ref": b.GrantRef}, now); err != nil {
			return false, err
		}
		return false, nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE promo_reservations SET state='consumed',revision=revision+1 WHERE grant_ref=$1`, b.GrantRef)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE promo_grants SET state='consumed',revision=revision+1 WHERE ref=$1`, b.GrantRef)
	if err != nil {
		return false, err
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-consume:"+event)).String()
	if err = refundAudit(ctx, tx, id, "verified_provider_poll", "paid_discount_consumed", "promo_consumed", map[string]string{"event_id": event, "order_id": a.OrderID, "grant_ref": b.GrantRef}, now); err != nil {
		return false, err
	}
	return true, nil
}

// Explicit release after authoritative terminal no-charge/no-send only. UI
// abandon, quote expiry and missing provider response are never release proof.
func (s *PromoStore) Release(ctx context.Context, owner, order, reason string) error {
	if !validCatalogID(order) || !safeEvidenceRef.MatchString(reason) {
		return ErrPromoGrant
	}
	tx, _, revision, now, err := s.a.beginWithFence(ctx, owner, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.authorize(ctx, tx, owner, revision, ""); err != nil {
		return err
	}
	var ref, state string
	err = tx.QueryRowContext(ctx, `SELECT grant_ref,state FROM promo_reservations WHERE order_id=$1 AND user_id=$2 FOR UPDATE`, order, owner).Scan(&ref, &state)
	if err != nil {
		return err
	}
	if state == "released" {
		return tx.Commit()
	}
	if state != "reserved" {
		return ErrPromoReserved
	}
	var unresolved bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='paid') OR EXISTS(SELECT 1 FROM payment_attempts WHERE order_id=$1 AND (state<>'terminal' OR external_tx IS NOT NULL OR COALESCE(provider_status,'') NOT IN ('definite_no_charge','local_no_send')))`, order).Scan(&unresolved)
	if err != nil {
		return err
	}
	if unresolved {
		return ErrPromoReserved
	}
	_, err = tx.ExecContext(ctx, `UPDATE promo_reservations SET state='released',revision=revision+1 WHERE grant_ref=$1`, ref)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE orders SET status='cancelled',allowed_actions=ARRAY['view','resolve'] WHERE id=$1`, order)
	if err != nil {
		return err
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-release:"+ref+":"+order)).String()
	if err = refundAudit(ctx, tx, id, actor.FromContext(ctx).ID, reason, "promo_released", map[string]string{"grant_ref": ref, "order_id": order}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// RedeemReward binds the existing user-facing service to the canonical atomic
// redemption. No separate legacy discount/expiry write or remote compensation.
func (s *PromoStore) RedeemReward(ctx context.Context, owner uuid.UUID, code string) (string, int64, string, error) {
	grant, err := s.Redeem(ctx, owner.String(), code)
	if err != nil {
		return "", 0, "", err
	}
	return grant.Kind, grant.Reward, grant.Ref, nil
}
