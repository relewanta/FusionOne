package entitlement

import (
	"math"
	"remnawave-fusion/internal/domain/billing"
	"sort"
	"sync"
	"time"
)

const DaySeconds int64 = 86400

type Clock interface{ Now() time.Time }

type Source struct {
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	OrderID string `json:"order_id"`
	Actor   string `json:"actor"`
	Reason  string `json:"reason"`
}

func (s Source) Key() string { return s.Kind + "/" + s.Ref }

// Payment is a previously verified authoritative input, not a provider adapter.
// Verified is a contract precondition, not proof of real PSP authentication.
type Payment struct {
	ID               string    `json:"id"`
	OrderID          string    `json:"order_id"`
	AccountID        string    `json:"account_id"`
	Currency         string    `json:"currency"`
	AmountMinor      int64     `json:"amount_minor"`
	PaidAt           time.Time `json:"paid_at"`
	ConfirmedAt      time.Time `json:"payment_confirmed_at"`
	AttemptCreatedAt time.Time `json:"attempt_created_at"`
	ReceivedAt       time.Time `json:"received_at"`
	Verified         bool      `json:"verified"`
}

type Period struct {
	Source         Source       `json:"source"`
	Days           int64        `json:"days"`
	Devices        int64        `json:"devices"`
	BaseDevices    int64        `json:"base_devices,omitempty"`
	PolicyID       string       `json:"policy_id"`
	Start          time.Time    `json:"start"`
	End            time.Time    `json:"end"`
	AllocatedStart time.Time    `json:"allocated_start"`
	AllocatedEnd   time.Time    `json:"allocated_end"`
	AllocatedAt    time.Time    `json:"allocated_at"`
	PaidAt         time.Time    `json:"paid_at"`
	ReceivedAt     time.Time    `json:"received_at"`
	AppliedAt      time.Time    `json:"applied_at"`
	NeedsAnchor    bool         `json:"needs_anchor"`
	AmountMinor    int64        `json:"amount_minor"`
	Terms          ServerTariff `json:"terms"`
}

type Addon struct {
	OrderID     string    `json:"order_id"`
	PeriodRef   string    `json:"period_ref"`
	Quantity    int64     `json:"quantity"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AmountMinor int64     `json:"amount_minor"`
	PaidAt      time.Time `json:"paid_at"`
	ReceivedAt  time.Time `json:"received_at"`
	AppliedAt   time.Time `json:"applied_at"`
	TermsHash   string    `json:"terms_hash"`
}

type Adjustment struct {
	ID        string    `json:"id"`
	Target    string    `json:"target"`
	OldEnd    time.Time `json:"old_end"`
	NewEnd    time.Time `json:"new_end"`
	Actor     string    `json:"actor"`
	Reason    string    `json:"reason"`
	AppliedAt time.Time `json:"applied_at"`
}

type Compensation struct {
	SourceRef string    `json:"source_ref"`
	DeltaNS   int64     `json:"delta_ns"`
	AppliedAt time.Time `json:"applied_at"`
}

type View struct {
	Revision      int64          `json:"revision"`
	Periods       []Period       `json:"periods"`
	Addons        []Addon        `json:"addons"`
	Money         []Payment      `json:"money"`
	Adjustments   []Adjustment   `json:"adjustments"`
	Compensations []Compensation `json:"compensations"`
}

type Result struct {
	Code        string    `json:"code"`
	Reason      string    `json:"reason,omitempty"`
	PeriodRef   string    `json:"period_ref,omitempty"`
	AmountMinor int64     `json:"amount_minor"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
}

// Ledger serializes a single account in memory only. Its mutex proves no SQL
// locks, transaction isolation, external event ordering or physical VPN rights.
type Ledger struct {
	mu               sync.Mutex
	account          string
	clock            Clock
	millisecondStart bool
	revision         int64
	periods          map[string]Period
	nonpaidIntent    map[string]string
	addons           map[string]Addon
	money            map[string]Payment
	intents          map[string]string
	orders           map[string]string
	outcomes         map[string]Result
	adjustments      map[string]Adjustment
	compensations    map[string]Compensation
}

// EnableMillisecondStart binds the stock Panel time quantum for new rights.
// Financial facts and historical periods retain their original precision.
func (l *Ledger) EnableMillisecondStart() { l.millisecondStart = true }

// Retained for the separately guarded historical test startup adapter.
func (l *Ledger) EnableTestMillisecondStart() { l.EnableMillisecondStart() }

func ceilMillisecond(t time.Time) time.Time {
	if t.Nanosecond()%int(time.Millisecond) == 0 {
		return t
	}
	return t.Truncate(time.Millisecond).Add(time.Millisecond)
}

func New(account string, clock Clock) (*Ledger, error) {
	if account == "" || clock == nil {
		return nil, InvalidInput
	}
	return &Ledger{account: account, clock: clock, periods: map[string]Period{}, nonpaidIntent: map[string]string{}, addons: map[string]Addon{}, money: map[string]Payment{}, intents: map[string]string{}, orders: map[string]string{}, outcomes: map[string]Result{}, adjustments: map[string]Adjustment{}, compensations: map[string]Compensation{}}, nil
}

func utc(t time.Time) time.Time { return t.Round(0).UTC() }

// PaymentWithin proves a half-open time window without inventing paid_at.
// An authenticated confirmation strictly before the end is an upper bound;
// the durably created attempt is a lower bound for that same transaction.
func PaymentWithin(paidAt, confirmedAt, attemptAt, start, end time.Time) bool {
	if start.IsZero() || end.IsZero() || !start.Before(end) {
		return false
	}
	if !paidAt.IsZero() {
		return !paidAt.Before(start) && paidAt.Before(end)
	}
	return !attemptAt.IsZero() && !confirmedAt.IsZero() && !attemptAt.Before(start) && !confirmedAt.Before(attemptAt) && confirmedAt.Before(end)
}

func dayDuration(days int64) (time.Duration, error) {
	if days <= 0 || days > math.MaxInt64/(DaySeconds*1_000_000_000) {
		return 0, Code("duration_overflow")
	}
	return time.Duration(days*DaySeconds) * time.Second, nil
}

func addTime(t time.Time, d time.Duration) (time.Time, error) {
	n := utc(t.Add(d))
	if n.Year() < 1 || n.Year() > 9999 {
		return time.Time{}, Code("time_overflow")
	}
	return n, nil
}

func active(p Period, at time.Time) bool { return !at.Before(p.Start) && at.Before(p.End) }

func (l *Ledger) tail(now time.Time) time.Time {
	end := now
	for _, p := range l.periods {
		if p.End.After(end) {
			end = p.End
		}
	}
	return end
}

func (l *Ledger) receive(payment Payment, intent string) string {
	if !payment.Verified {
		return "authoritative_payment_required"
	}
	if payment.ID == "" || payment.OrderID == "" || payment.AccountID != l.account || payment.AmountMinor < 0 || payment.Currency == "" || (payment.PaidAt.IsZero() && payment.ConfirmedAt.IsZero()) || payment.ReceivedAt.IsZero() || utc(l.clock.Now()).Before(payment.ReceivedAt) || (!payment.ConfirmedAt.IsZero() && utc(l.clock.Now()).Before(payment.ConfirmedAt)) {
		return "invalid_payment"
	}
	payment.PaidAt, payment.ConfirmedAt, payment.ReceivedAt = utc(payment.PaidAt), utc(payment.ConfirmedAt), utc(payment.ReceivedAt)
	// Receipt time is an observation: a redelivery never rewrites first receipt.
	financial := payment
	financial.ReceivedAt = time.Time{}
	intent = fingerprint(struct {
		Payment Payment
		Intent  string
	}{financial, intent})
	if previous, exists := l.intents[payment.ID]; exists {
		if previous != intent {
			return "replay_conflict"
		}
		return "replayed"
	}
	l.money[payment.ID], l.intents[payment.ID] = payment, intent
	if _, exists := l.orders[payment.OrderID]; exists {
		l.outcomes[payment.ID] = Result{Code: "resolution_required", Reason: "duplicate_order_payment", AmountMinor: payment.AmountMinor}
		return "duplicate_order_payment"
	}
	l.orders[payment.OrderID] = payment.ID
	return ""
}

func (l *Ledger) receiptResult(id, code string) Result {
	if code == "replayed" {
		result := l.outcomes[id]
		// Keep the original financial outcome, but expose canonical bounds after
		// a one-time activation compensation rather than obsolete provisional dates.
		if p, exists := l.periods[result.PeriodRef]; exists && p.Source.OrderID == l.money[id].OrderID {
			result.Start, result.End = p.Start, p.End
		}
		result.Code = "replayed"
		return result
	}
	if code == "duplicate_order_payment" {
		return l.outcomes[id]
	}
	return Result{Code: code}
}

func (l *Ledger) resolution(payment Payment, reason string) Result {
	r := Result{Code: "resolution_required", Reason: reason, AmountMinor: payment.AmountMinor}
	l.outcomes[payment.ID] = r
	return r
}

func (l *Ledger) GrantPaid(source Source, terms Terms, days, devices int64, payment Payment) Result {
	return l.grantPaid(source, terms, days, devices, payment, "", 0)
}

// The immutable server order binds the discount grant. Period rights retain
// original terms so the ordinary purchase discount does not leak into addons.
func (l *Ledger) GrantPaidDiscount(source Source, terms Terms, days, devices int64, payment Payment, grant string, percent int64) Result {
	if grant == "" || len(grant) > 160 || percent < 1 || percent > 100 {
		return Result{Code: "resolution_required", Reason: "discount_proof_required"}
	}
	return l.grantPaid(source, terms, days, devices, payment, grant, percent)
}
func (l *Ledger) grantPaid(source Source, terms Terms, days, devices int64, payment Payment, discountGrant string, discountPercent int64) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	intent := fingerprint(struct {
		Source          Source
		Terms           ServerTariff
		Days, Devices   int64
		DiscountGrant   string `json:",omitempty"`
		DiscountPercent int64  `json:",omitempty"`
	}{source, terms.Snapshot(), days, devices, discountGrant, discountPercent})
	if code := l.receive(payment, intent); code != "" {
		return l.receiptResult(payment.ID, code)
	}
	includedDevices := int64(terms.Snapshot().IncludedDevices)
	if includedDevices < 3 || includedDevices > 10 || source.Kind != "paid" || source.Ref == "" || source.OrderID != payment.OrderID || source.Actor == "" || source.Reason == "" || devices < includedDevices || payment.Currency != "RUB" {
		return l.resolution(payment, "invalid_source_or_terms")
	}
	duration, err := dayDuration(days)
	if err != nil {
		return l.resolution(payment, err.Error())
	}
	calc, err := Amount(terms, terms.Snapshot().BaseMinor, devices-includedDevices, days*DaySeconds)
	if discountPercent > 0 {
		calc, err = billing.AmountDiscounted(terms, terms.Snapshot().BaseMinor, devices-includedDevices, days*DaySeconds, discountPercent)
	}
	if err != nil {
		return l.resolution(payment, err.Error())
	}
	if calc.Decision != "ready" {
		return l.resolution(payment, calc.Decision)
	}
	if calc.AmountMinor != payment.AmountMinor {
		return l.resolution(payment, "payment_amount_mismatch")
	}
	if _, exists := l.periods[source.Key()]; exists {
		return l.resolution(payment, "duplicate_source")
	}
	now := utc(l.clock.Now())
	if err := l.checkPaidConfiguration(terms, devices, now); err != nil {
		return l.resolution(payment, "incompatible_future_configuration")
	}
	start := l.tail(now)
	anchor := now
	if l.millisecondStart {
		if start.Equal(now) {
			anchor = ceilMillisecond(now)
			start = anchor
		} else if start.Nanosecond()%int(time.Millisecond) != 0 {
			return l.resolution(payment, "native_time_precision")
		}
	}
	end, err := addTime(start, duration)
	if err != nil {
		return l.resolution(payment, err.Error())
	}
	p := Period{Source: source, Days: days, Devices: devices, BaseDevices: includedDevices, PolicyID: terms.Snapshot().PolicyID, Start: start, End: end, AllocatedStart: start, AllocatedEnd: end, AllocatedAt: now, PaidAt: utc(payment.PaidAt), ReceivedAt: utc(payment.ReceivedAt), NeedsAnchor: start.Equal(anchor), AmountMinor: calc.AmountMinor, Terms: terms.Snapshot()}
	// A continuous active interval has a fixed boundary, even if its successor
	// arrives exactly at that boundary. Only first activation/gap gets an anchor.
	for _, previous := range l.periods {
		if active(previous, now) || previous.End.Equal(now) {
			p.NeedsAnchor = false
		}
	}
	l.periods[source.Key()] = p
	l.revision++
	r := Result{Code: "granted", PeriodRef: source.Key(), AmountMinor: calc.AmountMinor, Start: start, End: end}
	l.outcomes[payment.ID] = r
	return r
}

func (l *Ledger) GrantNonpaid(source Source, policy string, days int64) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	if source.Kind != "trial" && source.Kind != "promo_days" && source.Kind != "automation" && source.Kind != "operator" {
		return Result{Code: "invalid_nonpaid_source"}
	}
	if source.Ref == "" || source.OrderID != "" || source.Actor == "" || source.Reason == "" || policy == "" {
		return Result{Code: "invalid_nonpaid_source"}
	}
	intent := fingerprint(struct {
		Source Source
		Policy string
		Days   int64
	}{source, policy, days})
	if previous, exists := l.nonpaidIntent[source.Key()]; exists {
		if previous != intent {
			return Result{Code: "replay_conflict"}
		}
		return Result{Code: "replayed", PeriodRef: source.Key()}
	}
	duration, err := dayDuration(days)
	if err != nil {
		return Result{Code: err.Error()}
	}
	now := utc(l.clock.Now())
	for _, p := range l.periods {
		if p.End.After(now) && p.PolicyID != policy {
			return Result{Code: "resolution_required", Reason: "incompatible_policy"}
		}
	}
	start := l.tail(now)
	if l.millisecondStart {
		if start.Equal(now) {
			start = ceilMillisecond(now)
		} else if start.Nanosecond()%int(time.Millisecond) != 0 {
			return Result{Code: "resolution_required", Reason: "native_time_precision"}
		}
	}
	end, err := addTime(start, duration)
	if err != nil {
		return Result{Code: err.Error()}
	}
	l.periods[source.Key()] = Period{Source: source, Days: days, Devices: 3, BaseDevices: 3, PolicyID: policy, Start: start, End: end, AllocatedStart: start, AllocatedEnd: end, AllocatedAt: now}
	l.nonpaidIntent[source.Key()] = intent
	l.revision++
	return Result{Code: "granted", PeriodRef: source.Key(), Start: start, End: end}
}

func (l *Ledger) ConfirmActivation(ref string) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, exists := l.periods[ref]
	if !exists || p.Source.Kind != "paid" {
		return Result{Code: "paid_source_required"}
	}
	if !p.AppliedAt.IsZero() {
		return Result{Code: "replayed", PeriodRef: ref, Start: p.Start, End: p.End}
	}
	now := utc(l.clock.Now())
	if now.Before(p.Start) {
		return Result{Code: "not_due"}
	}
	if l.millisecondStart && (p.Start.Nanosecond()%int(time.Millisecond) != 0 || p.End.Nanosecond()%int(time.Millisecond) != 0) {
		return Result{Code: "resolution_required", Reason: "native_time_precision"}
	}
	if p.NeedsAnchor {
		anchor := now
		if l.millisecondStart {
			anchor = ceilMillisecond(now)
		}
		delta := anchor.Sub(p.Start)
		if !p.Start.Add(delta).Equal(anchor) {
			return Result{Code: "time_overflow"}
		}
		// Do not invent how to compensate a separately paid addon in an unknown
		// activation state. Preserve it and require an explicit resolution.
		for _, a := range l.addons {
			if a.PeriodRef == ref && delta != 0 {
				return Result{Code: "resolution_required", Reason: "addon_activation_conflict"}
			}
		}
		shifted := map[string]Period{}
		for key, candidate := range l.periods {
			if key != ref && candidate.Start.Before(p.End) {
				continue
			}
			if candidate.PolicyID != p.PolicyID {
				return Result{Code: "resolution_required", Reason: "incompatible_activation_tail"}
			}
			if l.millisecondStart && (candidate.Start.Nanosecond()%int(time.Millisecond) != 0 || candidate.End.Nanosecond()%int(time.Millisecond) != 0) {
				return Result{Code: "resolution_required", Reason: "native_time_precision"}
			}
			var err error
			candidate.Start, err = addTime(candidate.Start, delta)
			if err != nil {
				return Result{Code: err.Error()}
			}
			candidate.End, err = addTime(candidate.End, delta)
			if err != nil {
				return Result{Code: err.Error()}
			}
			shifted[key] = candidate
		}
		for key, candidate := range shifted {
			l.periods[key] = candidate
		}
		p = l.periods[ref]
		l.compensations[ref] = Compensation{SourceRef: ref, DeltaNS: int64(delta), AppliedAt: now}
	}
	p.AppliedAt, p.NeedsAnchor = now, false
	l.periods[ref] = p
	l.revision++
	return Result{Code: "applied", PeriodRef: ref, Start: p.Start, End: p.End}
}

type quoteSnapshot struct {
	AccountID, OrderID, PeriodRef    string
	Revision, Quantity, OriginalCap  int64
	CreatedAt, ValidUntil, PeriodEnd time.Time
	Terms                            ServerTariff
	Calculation                      Calculation
}

type Quote struct{ snapshot quoteSnapshot }

func (q Quote) Hash() string             { return fingerprint(q.snapshot) }
func (q Quote) Calculation() Calculation { return q.snapshot.Calculation }
func (q Quote) Terms() ServerTariff      { return q.snapshot.Terms }
func (q Quote) OriginalCap() int64       { return q.snapshot.OriginalCap }

func (l *Ledger) QuoteAddon(order string, choice Selection, validUntil time.Time) (Quote, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := utc(l.clock.Now())
	validUntil = utc(validUntil)
	if order == "" || choice.Quantity <= 0 || !validUntil.After(now) {
		return Quote{}, InvalidInput
	}
	for ref, p := range l.periods {
		if p.Source.Kind != "paid" || !active(p, now) {
			continue
		}
		if validUntil.After(p.End) {
			return Quote{}, Code("invalid_quote_window")
		}
		terms, err := TermsFromServer(p.Terms)
		if err != nil {
			return Quote{}, err
		}
		remaining := p.End.Sub(now)
		if remaining <= 0 {
			return Quote{}, Code("period_expired")
		}
		calc, err := billing.AmountForDuration(terms, 0, choice.Quantity, remaining)
		if err != nil {
			return Quote{}, err
		}
		return Quote{snapshot: quoteSnapshot{AccountID: l.account, OrderID: order, PeriodRef: ref, Revision: l.revision, Quantity: choice.Quantity, OriginalCap: l.capAt(now), CreatedAt: now, ValidUntil: validUntil, PeriodEnd: p.End, Terms: p.Terms, Calculation: calc}}, nil
	}
	return Quote{}, Code("active_paid_period_required")
}

func (l *Ledger) ApplyAddon(q Quote, payment Payment) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	if code := l.receive(payment, q.Hash()); code != "" {
		return l.receiptResult(payment.ID, code)
	}
	s := q.snapshot
	p, exists := l.periods[s.PeriodRef]
	now := utc(l.clock.Now())
	if s.AccountID != l.account || s.OrderID != payment.OrderID || !exists || payment.Currency != "RUB" {
		return l.resolution(payment, "quote_mismatch")
	}
	if s.Calculation.Decision != "ready" {
		return l.resolution(payment, s.Calculation.Decision)
	}
	if payment.AmountMinor != s.Calculation.AmountMinor {
		return l.resolution(payment, "payment_amount_mismatch")
	}
	if s.Revision != l.revision || !p.End.Equal(s.PeriodEnd) || p.Terms != s.Terms {
		return l.resolution(payment, "stale_quote")
	}
	if now.Before(s.CreatedAt) || !now.Before(s.ValidUntil) || !PaymentWithin(payment.PaidAt, payment.ConfirmedAt, payment.AttemptCreatedAt, s.CreatedAt, s.ValidUntil) {
		return l.resolution(payment, "quote_expired")
	}
	if !active(p, now) {
		return l.resolution(payment, "period_expired")
	}
	cap := l.capAt(now)
	if cap > math.MaxInt64-s.Quantity {
		return l.resolution(payment, "devices_overflow")
	}
	l.addons[payment.OrderID] = Addon{OrderID: payment.OrderID, PeriodRef: s.PeriodRef, Quantity: s.Quantity, Start: now, End: s.PeriodEnd, AmountMinor: payment.AmountMinor, PaidAt: utc(payment.PaidAt), ReceivedAt: utc(payment.ReceivedAt), AppliedAt: now, TermsHash: fingerprint(s.Terms)}
	l.revision++
	r := Result{Code: "granted", PeriodRef: s.PeriodRef, AmountMinor: payment.AmountMinor, Start: now, End: s.PeriodEnd}
	l.outcomes[payment.ID] = r
	return r
}

type Preview struct {
	id, target, actor, reason string
	account                   string
	oldEnd, newEnd            time.Time
	revision                  int64
}

func (p Preview) NewEnd() time.Time { return p.newEnd }

func (l *Ledger) PreviewShorten(id, target, actor, reason string, seconds int64) (Preview, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id == "" || actor != "owner" || reason == "" || seconds <= 0 || seconds > math.MaxInt64/1_000_000_000 {
		return Preview{}, InvalidInput
	}
	p, exists := l.periods[target]
	if !exists {
		return Preview{}, Code("source_not_found")
	}
	if p.Source.Kind == "paid" {
		return Preview{}, Code("paid_resolution_required")
	}
	end := p.End.Add(-time.Duration(seconds) * time.Second)
	now := utc(l.clock.Now())
	if end.Before(p.Start) || (now.After(p.Start) && end.Before(now)) {
		return Preview{}, Code("used_rights_protected")
	}
	return Preview{id: id, target: target, actor: actor, reason: reason, account: l.account, oldEnd: p.End, newEnd: end, revision: l.revision}, nil
}

func (l *Ledger) ApplyAdjustment(preview Preview) Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	if preview.account != l.account {
		return Result{Code: "invalid_preview"}
	}
	if old, exists := l.adjustments[preview.id]; exists {
		if old.Target != preview.target || !old.NewEnd.Equal(preview.newEnd) || old.Actor != preview.actor || old.Reason != preview.reason {
			return Result{Code: "replay_conflict"}
		}
		return Result{Code: "replayed", PeriodRef: old.Target, End: old.NewEnd}
	}
	p, exists := l.periods[preview.target]
	if !exists || preview.id == "" || preview.actor != "owner" || preview.reason == "" {
		return Result{Code: "invalid_preview"}
	}
	if p.Source.Kind == "paid" {
		return Result{Code: "paid_resolution_required"}
	}
	if preview.revision != l.revision || !p.End.Equal(preview.oldEnd) {
		return Result{Code: "stale_revision"}
	}
	if preview.newEnd.Before(p.Start) || (utc(l.clock.Now()).After(p.Start) && preview.newEnd.Before(utc(l.clock.Now()))) {
		return Result{Code: "used_rights_protected"}
	}
	p.End = preview.newEnd
	l.periods[preview.target] = p
	l.adjustments[preview.id] = Adjustment{ID: preview.id, Target: preview.target, OldEnd: preview.oldEnd, NewEnd: preview.newEnd, Actor: preview.actor, Reason: preview.reason, AppliedAt: utc(l.clock.Now())}
	l.revision++
	return Result{Code: "adjusted", PeriodRef: preview.target, End: preview.newEnd}
}

func (l *Ledger) capAt(at time.Time) int64 {
	var cap int64
	for ref, p := range l.periods {
		if !active(p, at) {
			continue
		}
		cap = p.Devices
		for _, a := range l.addons {
			if a.PeriodRef == ref && !at.Before(a.Start) && at.Before(a.End) {
				cap += a.Quantity
			}
		}
	}
	return cap
}

func (l *Ledger) CapAt(at time.Time) int64 { l.mu.Lock(); defer l.mu.Unlock(); return l.capAt(utc(at)) }

func (l *Ledger) View() View {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := View{Revision: l.revision, Periods: []Period{}, Addons: []Addon{}, Money: []Payment{}, Adjustments: []Adjustment{}, Compensations: []Compensation{}}
	for _, x := range l.periods {
		v.Periods = append(v.Periods, x)
	}
	for _, x := range l.addons {
		v.Addons = append(v.Addons, x)
	}
	for _, x := range l.money {
		v.Money = append(v.Money, x)
	}
	for _, x := range l.adjustments {
		v.Adjustments = append(v.Adjustments, x)
	}
	for _, x := range l.compensations {
		v.Compensations = append(v.Compensations, x)
	}
	sort.Slice(v.Periods, func(i, j int) bool { return v.Periods[i].Source.Key() < v.Periods[j].Source.Key() })
	sort.Slice(v.Addons, func(i, j int) bool { return v.Addons[i].OrderID < v.Addons[j].OrderID })
	sort.Slice(v.Money, func(i, j int) bool { return v.Money[i].ID < v.Money[j].ID })
	sort.Slice(v.Adjustments, func(i, j int) bool { return v.Adjustments[i].ID < v.Adjustments[j].ID })
	sort.Slice(v.Compensations, func(i, j int) bool { return v.Compensations[i].SourceRef < v.Compensations[j].SourceRef })
	return v
}
