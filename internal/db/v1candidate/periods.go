package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
)

var ErrAllocationResolution = errors.New("allocation_requires_resolution")
var ErrActivationProof = errors.New("terminal_activation_proof_required")

// NonpaidAuthority authenticates the actual server-side actor/command and its
// CURRENT account revision. Source strings alone are never permission to grant.
// No HTTP or legacy consumer is wired to this candidate port until T098.
type NonpaidAuthority interface {
	AuthorizeNonpaid(context.Context, string, int64, entitlement.Source, catalog.ServerPolicy, int64) error
}

// ActivationBoundary binds terminal enforcement to the EXACT provisional target.
// An API 200, GET observation or ordinary boolean is NOT a production verifier.
// The real native queue/terminal verifier remains T035/T092; nil closes the port.
type ActivationBoundary struct {
	OwnerID, PeriodID, PolicyHash           string
	AnchorVersion, Devices, AccountRevision int64
	Start, End, ConfirmedAt                 time.Time
}
type ActivationAuthority interface {
	VerifyActivation(context.Context, ActivationBoundary) error
}
type PeriodAllocator struct {
	db               *sql.DB
	now              func() time.Time
	nonpaid          NonpaidAuthority
	activation       ActivationAuthority
	quota            *QuotaStore
	devices          *DeviceAdmissionStore
	txClock          func(context.Context, *sql.Tx) (time.Time, error)
	millisecondStart bool
}

// EnableMillisecondStart is bound at startup for the stock Panel profile only.
// It changes new starts/activation anchors, never stored financial timestamps.
func (a *PeriodAllocator) EnableMillisecondStart() { a.millisecondStart = true }

// EnableTestMillisecondStart is restricted to a dedicated test database and
// must be called during startup before the allocator is shared with workers.
func (a *PeriodAllocator) EnableTestMillisecondStart(ctx context.Context) error {
	var name string
	if a == nil || a.db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name) != nil || !strings.HasPrefix(name, "fusion_r1_test_rub_") {
		return orderdraft.ErrInvalid
	}
	a.EnableMillisecondStart()
	return nil
}

func NewPeriodAllocator(ctx context.Context, db *sql.DB, now func() time.Time, nonpaid NonpaidAuthority, activation ActivationAuthority) (*PeriodAllocator, error) {
	if now == nil {
		return nil, orderdraft.ErrInvalid
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return nil, err
	}
	return &PeriodAllocator{db: db, now: now, nonpaid: nonpaid, activation: activation}, nil
}

// PeriodTerms is a WHOLE sourced right, never independent maxima. Original bounds
// remain immutable after activation compensation. State is not native readiness.
type PeriodTerms struct {
	ID, OwnerID, State, PolicyHash                      string
	Period                                              entitlement.Period
	Quote                                               *orderdraft.Quote
	Policy                                              catalog.Policy
	AnchorVersion, AppliedAnchorVersion, PeriodRevision int64
}
type EntitlementTerms struct {
	AccountRevision         int64
	Current, Next, NextPaid *PeriodTerms
	AccountState            string
	Devices                 int64
	Expiry, NextTransition  *time.Time
	SubscriptionExpiry      *time.Time
	Generation              int64
	ordinaryExpiry          *time.Time
	coveredRenewals         []PeriodTerms
}

const periodSelect = `SELECT p.id,p.user_id,p.source_kind,p.source_ref,COALESCE(p.source_order::text,''),p.actor,p.reason,p.duration_days,p.policy_snapshot,p.policy_hash,p.base_devices,p.paid_devices,p.starts_at,p.ends_at,p.allocated_starts_at,p.allocated_ends_at,p.allocated_at,p.activation_confirmed_at,p.needs_activation_anchor,p.anchor_version,p.applied_anchor_version,p.revision,p.state,f.amount_minor,f.paid_at,f.received_at FROM access_periods p LEFT JOIN financial_events f ON f.order_id=p.source_order AND f.user_id=p.user_id AND f.kind='paid'`

func scanPeriod(row catalogScanner) (PeriodTerms, error) {
	var r PeriodTerms
	var raw []byte
	var at, paid, received sql.NullTime
	var amount sql.NullInt64
	var baseDevices, paidDevices int64
	p := &r.Period
	err := row.Scan(&r.ID, &r.OwnerID, &p.Source.Kind, &p.Source.Ref, &p.Source.OrderID, &p.Source.Actor, &p.Source.Reason, &p.Days, &raw, &r.PolicyHash, &baseDevices, &paidDevices, &p.Start, &p.End, &p.AllocatedStart, &p.AllocatedEnd, &p.AllocatedAt, &at, &p.NeedsAnchor, &r.AnchorVersion, &r.AppliedAnchorVersion, &r.PeriodRevision, &r.State, &amount, &paid, &received)
	if err != nil {
		return r, err
	}
	p.BaseDevices = baseDevices
	p.Devices = baseDevices + paidDevices
	if at.Valid {
		p.AppliedAt = at.Time.UTC()
	}
	if p.Source.Kind == "paid" {
		q, err := orderdraft.Restore(raw, r.PolicyHash)
		if err != nil {
			return r, err
		}
		r.Quote = &q
		s := q.Snapshot()
		if !amount.Valid || !received.Valid || s.AmountMinor != amount.Int64 || s.Devices != p.Devices || s.Terms.DurationDays != p.Days {
			return r, ErrAllocationResolution
		}
		terms, err := catalog.RestoreOwned(s.Terms, s.TermsHash)
		if err != nil {
			return r, err
		}
		billing, err := terms.BillingTerms()
		if err != nil {
			return r, err
		}
		p.Terms = billing.Snapshot()
		if baseDevices != int64(terms.IncludedDevices()) || paidDevices != s.Devices-baseDevices {
			return r, ErrAllocationResolution
		}
		p.PolicyID = s.Terms.PolicyHash
		p.AmountMinor = amount.Int64
		if paid.Valid {
			p.PaidAt = paid.Time.UTC()
		}
		p.ReceivedAt = received.Time.UTC()
		r.Policy, err = catalog.NewPolicy(s.Terms.Policy)
		if err != nil {
			return r, err
		}
	} else {
		if baseDevices != 3 || paidDevices != 0 {
			return r, ErrAllocationResolution
		}
		var policy catalog.ServerPolicy
		if err := json.Unmarshal(raw, &policy); err != nil {
			return r, err
		}
		var err error
		r.Policy, err = catalog.NewPolicy(policy)
		if err != nil || r.Policy.Hash() != r.PolicyHash {
			return r, ErrAllocationResolution
		}
		p.PolicyID = r.PolicyHash
	}
	p.Start = p.Start.UTC()
	p.End = p.End.UTC()
	p.AllocatedStart = p.AllocatedStart.UTC()
	p.AllocatedEnd = p.AllocatedEnd.UTC()
	p.AllocatedAt = p.AllocatedAt.UTC()
	return r, nil
}
func loadPeriods(ctx context.Context, tx *sql.Tx, owner string) ([]PeriodTerms, error) {
	rows, err := tx.QueryContext(ctx, periodSelect+` WHERE p.user_id=$1 ORDER BY p.starts_at,p.id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeriodTerms
	for rows.Next() {
		p, err := scanPeriod(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func allocationLedger(ctx context.Context, tx *sql.Tx, owner string, at time.Time, stored []PeriodTerms) (*entitlement.Ledger, error) {
	var periods []entitlement.Period
	keys := map[string]string{}
	for _, r := range stored {
		if r.State != "cancelled" {
			periods = append(periods, r.Period)
			keys[r.ID] = r.Period.Source.Key()
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT source_order,period_id,quantity,starts_at,ends_at FROM device_extensions WHERE user_id=$1 AND state='active'`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var addons []entitlement.Addon
	for rows.Next() {
		var a entitlement.Addon
		var pid string
		if err := rows.Scan(&a.OrderID, &pid, &a.Quantity, &a.Start, &a.End); err != nil {
			return nil, err
		}
		a.PeriodRef = keys[pid]
		addons = append(addons, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entitlement.NewAllocationLedger(owner, entitlement.FixedAllocationClock{At: at}, periods, addons)
}
func (a *PeriodAllocator) begin(ctx context.Context, owner string) (*sql.Tx, string, int64, time.Time, error) {
	return a.beginWithFence(ctx, owner, false)
}
func (a *PeriodAllocator) beginWithFence(ctx context.Context, owner string, policyFence bool) (*sql.Tx, string, int64, time.Time, error) {
	if !validCatalogID(owner) {
		return nil, "", 0, time.Time{}, orderdraft.ErrInvalid
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", 0, time.Time{}, err
	}
	if policyFence {
		if err = inboundSaleLock(ctx, tx); err != nil {
			tx.Rollback()
			return nil, "", 0, time.Time{}, err
		}
	}
	var state string
	var rev int64
	if err = tx.QueryRowContext(ctx, `SELECT access_state,revision FROM users WHERE id=$1 FOR UPDATE`, owner).Scan(&state, &rev); err != nil {
		tx.Rollback()
		return nil, "", 0, time.Time{}, err
	}
	at, clockErr := a.transactionTime(ctx, tx)
	if clockErr != nil {
		tx.Rollback()
		return nil, "", 0, time.Time{}, clockErr
	}
	at = at.Round(0).UTC()
	if at.IsZero() || at.Year() < 1 || at.Year() > 9999 || at.Nanosecond()%1000 != 0 {
		tx.Rollback()
		return nil, "", 0, time.Time{}, orderdraft.ErrInvalid
	}
	return tx, state, rev, at, nil
}
func findSource(stored []PeriodTerms, source entitlement.Source) *PeriodTerms {
	for _, p := range stored {
		if p.Period.Source.Key() == source.Key() {
			v := p
			return &v
		}
	}
	return nil
}
func insertPeriod(ctx context.Context, tx *sql.Tx, owner string, p entitlement.Period, raw []byte, digest string) (PeriodTerms, error) {
	id := uuid.NewString()
	state := "pending_activation"
	if p.Start.After(p.AllocatedAt) {
		state = "future"
	}
	baseDevices := p.BaseDevices
	if baseDevices == 0 {
		baseDevices = 3 // existing nonpaid benefit policy
	}
	if baseDevices < 3 || baseDevices > 10 || p.Devices < baseDevices {
		return PeriodTerms{}, orderdraft.ErrInvalid
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO access_periods(id,user_id,source_kind,source_ref,source_order,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,allocated_at,allocated_starts_at,allocated_ends_at,needs_activation_anchor,anchor_version,revision,state) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,1,$11,$12,$13,$14,$15,$16,$17,$18,1,1,$19)`, id, owner, p.Source.Kind, p.Source.Ref, p.Source.OrderID, p.Source.Actor, p.Source.Reason, p.Days, string(raw), digest, baseDevices, p.Devices-baseDevices, p.Start, p.End, p.AllocatedAt, p.AllocatedStart, p.AllocatedEnd, p.NeedsAnchor, state)
	if err != nil {
		return PeriodTerms{}, err
	}
	return scanPeriod(tx.QueryRowContext(ctx, periodSelect+` WHERE p.id=$1`, id))
}

// AllocatePaid consumes only the durable T024 paid event/job. Delayed/banned,
// refunded or incompatible purchases keep their money facts for resolution.
func (a *PeriodAllocator) AllocatePaid(ctx context.Context, order, owner string) (PeriodTerms, error) {
	return a.allocatePaid(ctx, order, owner, nil)
}

func (a *PeriodAllocator) allocatePaid(ctx context.Context, order, owner string, guard func(*sql.Tx, time.Time) error) (PeriodTerms, error) {
	if !validCatalogID(order) {
		return PeriodTerms{}, orderdraft.ErrInvalid
	}
	tx, state, rev, now, err := a.begin(ctx, owner)
	if err != nil {
		return PeriodTerms{}, err
	}
	defer tx.Rollback()
	if guard != nil {
		if err = guard(tx, now); err != nil {
			return PeriodTerms{}, err
		}
	}
	source := entitlement.Source{Kind: "paid", Ref: order, OrderID: order, Actor: "verified_paid_order", Reason: "ordinary_purchase"}
	stored, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return PeriodTerms{}, err
	}
	if old := findSource(stored, source); old != nil {
		return *old, tx.Commit()
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, order, owner))
	if err != nil {
		return PeriodTerms{}, err
	}
	if d.Quote.Snapshot().Kind != "ordinary_period" {
		return PeriodTerms{}, orderdraft.ErrInvalid
	}
	var event, jobState, kind, currency string
	var amount int64
	var paid, confirmed sql.NullTime
	var received time.Time
	err = tx.QueryRowContext(ctx, `SELECT f.id,j.state,f.kind,f.amount_minor,f.currency,f.paid_at,f.received_at,f.payment_confirmed_at FROM fulfillment_jobs j JOIN financial_events f ON f.id=j.paid_event_id AND f.order_id=j.order_id AND f.user_id=j.user_id WHERE j.order_id=$1 AND j.user_id=$2 FOR UPDATE OF j`, order, owner).Scan(&event, &jobState, &kind, &amount, &currency, &paid, &received, &confirmed)
	if err != nil {
		return PeriodTerms{}, err
	}
	resolution := func() (PeriodTerms, error) {
		_, e := tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state='resolution_required',lease_token=NULL,lease_until=NULL,updated_at=$2 WHERE order_id=$1`, order, now)
		if e != nil {
			return PeriodTerms{}, e
		}
		if e = tx.Commit(); e != nil {
			return PeriodTerms{}, e
		}
		return PeriodTerms{}, ErrAllocationResolution
	}
	if kind != "paid" || amount != d.Quote.Snapshot().AmountMinor || currency != "RUB" || state != "enabled" || rev != d.AccountRevision || d.Status != "paid" || jobState != "pending" {
		return resolution()
	}
	ledger, err := allocationLedger(ctx, tx, owner, now, stored)
	if err != nil {
		return PeriodTerms{}, err
	}
	if a.millisecondStart {
		ledger.EnableMillisecondStart()
	}
	s := d.Quote.Snapshot()
	terms, err := catalog.RestoreOwned(s.Terms, s.TermsHash)
	if err != nil {
		return PeriodTerms{}, err
	}
	bt, err := terms.BillingTerms()
	if err != nil {
		return PeriodTerms{}, err
	}
	payment := entitlement.Payment{ID: event, OrderID: order, AccountID: owner, Currency: currency, AmountMinor: amount, PaidAt: paid.Time, ConfirmedAt: confirmed.Time, ReceivedAt: received, Verified: true}
	var result entitlement.Result
	if s.Discount != nil {
		if s.Discount.OwnerID != owner {
			return resolution()
		}
		result = ledger.GrantPaidDiscount(source, bt, s.Terms.DurationDays, s.Devices, payment, s.Discount.GrantRef, s.Discount.Percent)
	} else {
		result = ledger.GrantPaid(source, bt, s.Terms.DurationDays, s.Devices, payment)
	}
	if result.Code != "granted" {
		return resolution()
	}
	var period entitlement.Period
	for _, p := range ledger.View().Periods {
		if p.Source.Key() == source.Key() {
			period = p
		}
	}
	allocated, err := insertPeriod(ctx, tx, owner, period, d.Quote.Bytes(), d.Quote.Hash())
	if err != nil {
		return PeriodTerms{}, err
	}
	job := "allocated"
	orderStatus := "access_pending"
	if period.Start.After(now) {
		job = "purchased_scheduled"
		orderStatus = job
	}
	if _, err = tx.ExecContext(ctx, `UPDATE fulfillment_jobs SET state=$2,lease_token=NULL,lease_until=NULL,updated_at=$3 WHERE order_id=$1`, order, job, now); err != nil {
		return PeriodTerms{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE orders SET status=$2 WHERE id=$1`, order, orderStatus); err != nil {
		return PeriodTerms{}, err
	}
	if _, err = a.refresh(ctx, tx, owner, state, now); err != nil {
		return PeriodTerms{}, err
	}
	return allocated, tx.Commit()
}
func (a *PeriodAllocator) GrantNonpaid(ctx context.Context, owner string, source entitlement.Source, policy catalog.ServerPolicy, days int64) (PeriodTerms, error) {
	if a.nonpaid == nil {
		return PeriodTerms{}, errors.New("nonpaid_authority_required")
	}
	p, err := catalog.NewPolicy(policy)
	if err != nil {
		return PeriodTerms{}, err
	}
	tx, state, rev, now, err := a.begin(ctx, owner)
	if err != nil {
		return PeriodTerms{}, err
	}
	defer tx.Rollback()
	result, err := a.grantNonpaidTx(ctx, tx, owner, source, p, days, state, rev, now)
	if err != nil {
		return PeriodTerms{}, err
	}
	return result, tx.Commit()
}
func (a *PeriodAllocator) grantNonpaidTx(ctx context.Context, tx *sql.Tx, owner string, source entitlement.Source, p catalog.Policy, days int64, state string, rev int64, now time.Time) (PeriodTerms, error) {
	if a.nonpaid == nil {
		return PeriodTerms{}, errors.New("nonpaid_authority_required")
	}
	var err error
	if err = a.nonpaid.AuthorizeNonpaid(ctx, owner, rev, source, p.Snapshot(), days); err != nil {
		return PeriodTerms{}, err
	}
	stored, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return PeriodTerms{}, err
	}
	if old := findSource(stored, source); old != nil {
		if old.Period.Source != source || old.Period.Days != days || old.PolicyHash != p.Hash() {
			return PeriodTerms{}, ErrAllocationResolution
		}
		return *old, nil
	}
	if state != "enabled" {
		return PeriodTerms{}, ErrAllocationResolution
	}
	ledger, err := allocationLedger(ctx, tx, owner, now, stored)
	if err != nil {
		return PeriodTerms{}, err
	}
	if a.millisecondStart {
		ledger.EnableMillisecondStart()
	}
	result := ledger.GrantNonpaid(source, p.Hash(), days)
	if result.Code != "granted" {
		return PeriodTerms{}, fmt.Errorf("nonpaid_allocation: %s", result.Code)
	}
	var period entitlement.Period
	for _, v := range ledger.View().Periods {
		if v.Source.Key() == source.Key() {
			period = v
		}
	}
	raw, _ := json.Marshal(p.Snapshot())
	r, err := insertPeriod(ctx, tx, owner, period, raw, p.Hash())
	if err != nil {
		return PeriodTerms{}, err
	}
	if _, err = a.refresh(ctx, tx, owner, state, now); err != nil {
		return PeriodTerms{}, err
	}
	return r, nil
}
