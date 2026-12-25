package order

import "time"

// Commercial snapshot only: no provider/merchant secrets, squads or recovery data.
type PurchasedTerms struct {
	QuotedStart      *time.Time `json:"quoted_start,omitempty"`
	QuotedEnd        *time.Time `json:"quoted_end,omitempty"`
	OfferID          string     `json:"offer_id"`
	OfferRevision    int64      `json:"offer_revision"`
	SnapshotHash     string     `json:"snapshot_hash"`
	DurationDays     int64      `json:"duration_days,omitempty"`
	Devices          int64      `json:"devices,omitempty"`
	ExtraDevices     int64      `json:"extra_devices,omitempty"`
	Bytes            int64      `json:"bytes,string,omitempty"`
	BaseMinor        int64      `json:"base_minor,omitempty"`
	SeatRateMinor    int64      `json:"seat_rate_minor,omitempty"`
	RateBasisSeconds int64      `json:"rate_basis_seconds,omitempty"`
	Rounding         string     `json:"rounding_policy"`
	DiscountPercent  int64      `json:"discount_percent,omitempty"`
}
type Allocation struct {
	PeriodID string     `json:"period_id,omitempty"`
	Start    *time.Time `json:"start,omitempty"`
	End      *time.Time `json:"end,omitempty"`
	Credited int64      `json:"credited_bytes,string,omitempty"`
	Used     int64      `json:"used_bytes,string,omitempty"`
	Refunded int64      `json:"refunded_bytes,string,omitempty"`
}
type ReadView struct {
	Quote
	Purchased           PurchasedTerms `json:"purchased"`
	Allocation          *Allocation    `json:"allocation,omitempty"`
	PurchaseChannel     string         `json:"purchase_channel"`
	CreatedAt           time.Time      `json:"created_at"`
	PaymentURL          string         `json:"payment_url,omitempty"`
	PaymentMethod       int            `json:"payment_method,omitempty"`
	ActivationConfirmed bool           `json:"activation_confirmed,omitempty"`
	PaymentConfirmed    bool           `json:"payment_confirmed,omitempty"`
	Superseded          bool           `json:"superseded,omitempty"`
	RequiresReview      bool           `json:"requires_review,omitempty"`
	InvoiceExpiresAt    *time.Time     `json:"invoice_expires_at,omitempty"`
	AttemptState        string         `json:"attempt_state,omitempty"`
	ActivationDue       bool           `json:"activation_due"`
	DueSince            *time.Time     `json:"due_since,omitempty"`
}
type ConditionsPeriod struct {
	ID         string    `json:"id"`
	OrderID    string    `json:"order_id,omitempty"`
	SourceKind string    `json:"source_kind"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Devices    int64     `json:"devices"`
}
type Conditions struct {
	SchemaVersion     int               `json:"schema_version"`
	AccountState      string            `json:"account_state"`
	DirectReady       bool              `json:"direct_ready"`
	BypassReady       bool              `json:"bypass_ready"`
	Revision          int64             `json:"revision,string"`
	Generation        int64             `json:"generation,string"`
	ComputedAt        time.Time         `json:"computed_at"`
	Current           *ConditionsPeriod `json:"current,omitempty"`
	Next              *ConditionsPeriod `json:"next,omitempty"`
	NextPaid          *ConditionsPeriod `json:"next_paid,omitempty"`
	BypassRemaining   int64             `json:"bypass_remaining_bytes,string"`
	HistoricalOverrun int64             `json:"historical_overrun_bytes,string"`
}
