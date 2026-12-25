package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
	"net/url"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"strings"
	"time"
)

type OrderReads struct {
	a      *PeriodAllocator
	drafts *DraftStore
}

func NewOrderReads(a *PeriodAllocator, d *DraftStore) (*OrderReads, error) {
	if a == nil || d == nil || a.db != d.db {
		return nil, orderdraft.ErrInvalid
	}
	return &OrderReads{a, d}, nil
}
func (s *OrderReads) begin(ctx context.Context, owner string) (*sql.Tx, EntitlementTerms, time.Time, error) {
	if actor.FromContext(ctx).Authorize(actor.Self, owner) != nil {
		return nil, EntitlementTerms{}, time.Time{}, actor.ErrForbidden
	}
	tx, state, _, now, err := s.a.begin(ctx, owner)
	if err != nil {
		return nil, EntitlementTerms{}, now, err
	}
	terms, err := s.a.refresh(ctx, tx, owner, state, now)
	if err != nil {
		tx.Rollback()
		return nil, terms, now, err
	}
	return tx, terms, now, nil
}

// Same immutable draft validator, with only explicitly selected public extras.
type ownedOrderRow struct {
	catalogScanner
	actions                 pq.StringArray
	allocation, attempt     []byte
	paid, review, activated bool
}

func (r *ownedOrderRow) Scan(dest ...any) error {
	return r.catalogScanner.Scan(append(dest, &r.actions, &r.allocation, &r.attempt, &r.paid, &r.review, &r.activated)...)
}

var ownedOrderSelect = strings.TrimSuffix(draftSelect, " FROM orders") + `,allowed_actions,
 COALESCE((SELECT jsonb_build_object('period_id',p.id,'start',p.starts_at,'end',p.ends_at) FROM access_periods p WHERE p.source_order=o.id AND p.user_id=o.user_id),
 (SELECT jsonb_build_object('period_id',e.period_id,'start',e.starts_at,'end',e.ends_at) FROM device_extensions e WHERE e.source_order=o.id AND e.user_id=o.user_id),
 (SELECT jsonb_build_object('credited_bytes',g.credited_bytes::text,'used_bytes',g.allocated_used_bytes::text,'refunded_bytes',g.refunded_unused_bytes::text) FROM bypass_grants g WHERE g.source_order=o.id AND g.user_id=o.user_id),'null'::jsonb),
 COALESCE((SELECT jsonb_build_object('state',a.state,'url',a.payment_url,'expires_at',a.invoice_expires_at,'superseded',a.superseded_at IS NOT NULL) FROM payment_attempts a WHERE a.order_id=o.id AND a.user_id=o.user_id ORDER BY a.created_at DESC,a.id DESC LIMIT 1),'{}'::jsonb),
 EXISTS(SELECT 1 FROM financial_events f WHERE f.order_id=o.id AND f.user_id=o.user_id AND f.kind='paid'),
 EXISTS(SELECT 1 FROM fulfillment_jobs j WHERE j.order_id=o.id AND j.user_id=o.user_id AND j.state='resolution_required'),
 EXISTS(SELECT 1 FROM fulfillment_jobs j WHERE j.order_id=o.id AND j.user_id=o.user_id AND j.state='applied') FROM orders o`

func publicOwnedOrder(row catalogScanner, terms EntitlementTerms, now time.Time, directReady, bypassReady bool) (orderdto.ReadView, error) {
	extra := ownedOrderRow{catalogScanner: row}
	d, err := readDraft(&extra)
	if err != nil {
		return orderdto.ReadView{}, err
	}
	q := d.Quote.Snapshot()
	v := orderdto.ReadView{Quote: orderdto.Quote{SchemaVersion: 1, ID: d.ID, OwnerRef: d.OwnerID, Kind: q.Kind, AmountMinor: q.AmountMinor, Currency: q.Currency, Revision: d.AccountRevision, ValidUntil: d.ValidUntil.Format(time.RFC3339), Status: d.Status, AccessState: "pending", AllowedActions: []string{"view"}}, CreatedAt: d.CreatedAt, PurchaseChannel: d.Channel, PaymentMethod: d.PaymentMethod, PaymentConfirmed: extra.paid, ActivationConfirmed: extra.activated, RequiresReview: extra.review}
	v.Purchased = orderdto.PurchasedTerms{SnapshotHash: d.Quote.Hash(), OfferID: q.Terms.OfferID, OfferRevision: q.Terms.OfferRevision, DurationDays: q.Terms.DurationDays, Devices: q.Devices, BaseMinor: q.Terms.BaseMinor, SeatRateMinor: q.Terms.SeatRateMinor, RateBasisSeconds: q.Terms.RateBasisSeconds, Rounding: q.Rounding}
	if q.Bypass != nil {
		v.Purchased.OfferID = q.Bypass.ID
		v.Purchased.OfferRevision = q.Bypass.Revision
		v.Purchased.Bytes = q.Bypass.Bytes
	}
	if q.Addon != nil {
		v.Purchased.ExtraDevices = q.Units
		start, end := q.Addon.QuotedAt.UTC(), q.Addon.PeriodEnd.UTC()
		v.Purchased.QuotedStart = &start
		v.Purchased.QuotedEnd = &end
	}
	if q.Discount != nil {
		v.Purchased.DiscountPercent = q.Discount.Percent
	}
	if err = json.Unmarshal(extra.allocation, &v.Allocation); err != nil {
		return v, err
	}
	if v.Allocation != nil {
		if v.Allocation.Start != nil {
			at := v.Allocation.Start.UTC()
			v.Allocation.Start = &at
		}
		if v.Allocation.End != nil {
			at := v.Allocation.End.UTC()
			v.Allocation.End = &at
		}
	}
	var attempt struct {
		State      string     `json:"state"`
		URL        string     `json:"url"`
		ExpiresAt  *time.Time `json:"expires_at"`
		Superseded bool       `json:"superseded"`
	}
	if err = json.Unmarshal(extra.attempt, &attempt); err != nil {
		return v, err
	}
	v.AttemptState = attempt.State
	v.Superseded = attempt.Superseded
	expiry := d.ValidUntil
	if attempt.ExpiresAt != nil {
		expiry = invoiceDeadline(expiry, *attempt.ExpiresAt, d.PaymentMethod != 0 && q.Discount == nil)
	}
	if attempt.State == "pending" {
		v.InvoiceExpiresAt = &expiry
	}
	// Exposing an owner-bound existing invoice never creates or reconciles one.
	if d.Status == "pending" && attempt.State == "pending" && !attempt.Superseded && now.Before(expiry) && terms.AccountState == "enabled" {
		u, e := url.Parse(attempt.URL)
		if e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && !strings.ContainsAny(attempt.URL, "\r\n") {
			v.PaymentURL = attempt.URL
		}
	}
	allowed := map[string]bool{}
	switch d.Status {
	case "draft":
		if now.Before(d.ValidUntil) && terms.AccountState == "enabled" {
			allowed["pay"] = true
		} else if !now.Before(d.ValidUntil) {
			v.Status = "expired"
		}
	case "creating", "unknown", "resolution_required":
		allowed["resolve"] = true
		allowed["refund_request"] = true
		v.AccessState = "unknown"
	case "pending":
		allowed["resolve"] = true
		allowed["resume"] = v.PaymentURL != "" && terms.AccountState == "enabled"
		if !now.Before(expiry) {
			// Only our payment-wait window expired. Keep the durable attempt
			// pending: no no-charge proof, replacement create or lost late paid.
			v.Status = "expired"
		}
	case "paid", "access_pending":
		allowed["refresh"] = true
	}
	for _, action := range extra.actions {
		if allowed[action] {
			v.AllowedActions = append(v.AllowedActions, action)
		}
	}
	if terms.AccountState != "enabled" {
		v.AccessState = terms.AccountState
	}
	if v.Allocation != nil && v.Allocation.Start != nil && v.Allocation.End != nil {
		current := !now.Before(*v.Allocation.Start) && now.Before(*v.Allocation.End)
		v.ActivationDue = current && terms.AccountState == "enabled" && d.Status == "access_pending"
		if v.ActivationDue {
			v.DueSince = v.Allocation.Start
		}
		if !now.Before(*v.Allocation.End) {
			v.AccessState = "expired"
		}
	}
	if d.Status == "fulfilled" && v.AccessState == "pending" && ((q.Kind == "bypass_pack" && bypassReady) || (q.Kind != "bypass_pack" && directReady)) {
		v.AccessState = "ready"
	}
	if q.Kind == "bypass_pack" && d.Status == "access_pending" && terms.AccountState == "enabled" && terms.Current != nil && terms.Current.AppliedAnchorVersion == terms.Current.AnchorVersion {
		v.ActivationDue = true
		at := terms.Current.Period.Start
		v.DueSince = &at
	}
	return v, nil
}
func (s *OrderReads) Read(ctx context.Context, owner, id string) (orderdto.ReadView, error) {
	if !validCatalogID(id) {
		return orderdto.ReadView{}, orderdraft.ErrUnavailable
	}
	tx, terms, now, err := s.begin(ctx, owner)
	if err != nil {
		return orderdto.ReadView{}, err
	}
	defer tx.Rollback()
	direct, bypass, err := s.readiness(ctx, tx, owner, terms)
	if err != nil {
		return orderdto.ReadView{}, err
	}
	v, err := publicOwnedOrder(tx.QueryRowContext(ctx, ownedOrderSelect+` WHERE o.user_id=$1 AND o.id=$2`, owner, id), terms, now, direct, bypass)
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}

// CurrentSubscription returns the newest visible ordinary invoice independent of
// the number of drafts or unrelated purchases in the account's history.
func (s *OrderReads) CurrentSubscription(ctx context.Context, owner string) (*orderdto.ReadView, error) {
	tx, terms, now, err := s.begin(ctx, owner)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := publicOwnedOrder(tx.QueryRowContext(ctx, ownedOrderSelect+` WHERE o.user_id=$1 AND o.kind='ordinary_period'
  AND (o.status IN ('paid','access_pending','purchased_scheduled') OR
  (o.status='pending' AND EXISTS(SELECT 1 FROM payment_attempts a WHERE a.order_id=o.id AND a.superseded_at IS NULL)))
  ORDER BY o.created_at DESC,o.id DESC LIMIT 1`, owner), terms, now, false, false)
	if errors.Is(err, orderdraft.ErrUnavailable) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if v.Status == "expired" || v.Status == "pending" && v.PaymentURL == "" {
		return nil, tx.Commit()
	}
	return &v, tx.Commit()
}

func (s *OrderReads) History(ctx context.Context, owner string, limit int, before string) ([]orderdto.ReadView, error) {
	if limit < 1 || limit > 100 {
		return nil, orderdraft.ErrInvalid
	}
	tx, terms, now, err := s.begin(ctx, owner)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	direct, bypass, err := s.readiness(ctx, tx, owner, terms)
	if err != nil {
		return nil, err
	}
	query := ownedOrderSelect + ` WHERE o.user_id=$1`
	args := []any{owner, limit}
	if before != "" {
		if !validCatalogID(before) {
			return nil, orderdraft.ErrUnavailable
		}
		var at time.Time
		err = tx.QueryRowContext(ctx, `SELECT created_at FROM orders WHERE user_id=$1 AND id=$2`, owner, before).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, orderdraft.ErrUnavailable
		}
		if err != nil {
			return nil, err
		}
		query += ` AND (o.created_at,o.id)<($3,$4)`
		args = append(args, at, before)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY o.created_at DESC,o.id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	out := []orderdto.ReadView{}
	for rows.Next() {
		v, e := publicOwnedOrder(rows, terms, now, direct, bypass)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// HistoryForStaff exposes the same immutable, redacted order projection to
// authenticated support staff. The caller must carry the server-authenticated
// staff principal; owner IDs are never accepted from a browser cookie or DTO.
func (s *OrderReads) HistoryForStaff(ctx context.Context, owner string, limit int) ([]orderdto.ReadView, error) {
	principal := actor.FromContext(ctx)
	if principal.Authorize(actor.Support, "") != nil || !validCatalogID(owner) {
		return nil, actor.ErrForbidden
	}
	userContext := actor.WithContext(ctx, actor.Principal{Kind: actor.User, Channel: principal.Channel, ID: owner})
	return s.History(userContext, owner, limit, "")
}

func (s *OrderReads) Conditions(ctx context.Context, owner string) (orderdto.Conditions, error) {
	tx, terms, now, err := s.begin(ctx, owner)
	if err != nil {
		return orderdto.Conditions{}, err
	}
	defer tx.Rollback()
	out, err := s.conditions(ctx, tx, owner, terms, now)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *OrderReads) conditions(ctx context.Context, tx *sql.Tx, owner string, terms EntitlementTerms, now time.Time) (orderdto.Conditions, error) {
	var err error
	out := orderdto.Conditions{SchemaVersion: 1, AccountState: terms.AccountState, Revision: terms.AccountRevision, Generation: terms.Generation, ComputedAt: now}
	out.DirectReady, out.BypassReady, err = s.readiness(ctx, tx, owner, terms)
	if err != nil {
		return out, err
	}
	periods, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return out, err
	}
	ledger, err := allocationLedger(ctx, tx, owner, now, periods)
	if err != nil {
		return out, err
	}
	view := func(p *PeriodTerms) *orderdto.ConditionsPeriod {
		if p == nil {
			return nil
		}
		return &orderdto.ConditionsPeriod{ID: p.ID, OrderID: p.Period.Source.OrderID, SourceKind: p.Period.Source.Kind, Start: p.Period.Start, End: p.Period.End, Devices: ledger.CapAt(p.Period.Start)}
	}
	out.Current = view(terms.Current)
	if out.Current != nil {
		out.Current.Devices = terms.Devices
	}
	out.Next = view(terms.Next)
	out.NextPaid = view(terms.NextPaid)
	counter, e := readCounter(ctx, tx, owner)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if e == nil {
		out.BypassRemaining, e = counter.Remaining()
		if e != nil {
			return out, e
		}
		out.HistoricalOverrun = counter.Overrun
	}
	return out, nil
}

// Read committed native facts locally; a GET never invokes driver.Ready or sync.
func (s *OrderReads) readiness(ctx context.Context, tx *sql.Tx, owner string, terms EntitlementTerms) (bool, bool, error) {
	if terms.AccountState != "enabled" || terms.Current == nil || terms.Current.AppliedAnchorVersion != terms.Current.AnchorVersion {
		return false, false, nil
	}
	_, err := nativeActivationBoundary(ctx, tx, owner, terms, "ordinary", s.a.acceptStockObservations())
	if errors.Is(err, ErrActivationProof) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	_, err = nativeActivationBoundary(ctx, tx, owner, terms, "", s.a.acceptStockObservations())
	if errors.Is(err, ErrActivationProof) {
		return true, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var bypass bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM remote_identities r JOIN vpn_projection p ON p.identity_id=r.id WHERE r.user_id=$1 AND r.mode='bypass' AND r.state='current' AND p.desired->'native'->>'enabled'='true')`, owner).Scan(&bypass)
	return true, bypass, err
}
