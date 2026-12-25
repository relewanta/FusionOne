package integration

const JSMaxSafeMinor int64 = 9007199254740991

// Known distinguishes absent capabilities from a legitimate explicit zero.
type IntCapability struct {
	Known bool  `json:"known"`
	Value int64 `json:"value"`
}

type MerchantCapabilities struct {
	Provider              string        `json:"provider"`
	Merchant              string        `json:"merchant"`
	Currency              string        `json:"currency"`
	MinimumMinor          IntCapability `json:"minimum_minor"`
	MaximumMinor          IntCapability `json:"maximum_minor"`
	ReferenceMaxBytes     IntCapability `json:"reference_max_bytes"`
	ManualReviewMissingID bool          `json:"manual_review_missing_id"`
	RegistryRecovery      bool          `json:"registry_recovery"`
	OffHostIndex          bool          `json:"off_host_index"`
	Scope                 string        `json:"scope"`
	PaymentMethods        []int         `json:"payment_methods,omitempty"`
}

func (c MerchantCapabilities) CheckLocalQuote(amount int64, reference string) string {
	if c.Scope != "synthetic" && c.CheckExternalCheckout() != "verified_external_checkout" {
		return "capability_required"
	}
	if c.Provider == "" || c.Merchant == "" || c.Currency != "RUB" || !c.MinimumMinor.Known || !c.MaximumMinor.Known || !c.ReferenceMaxBytes.Known {
		return "capability_required"
	}
	minimum, maximum, referenceMax := c.MinimumMinor.Value, c.MaximumMinor.Value, c.ReferenceMaxBytes.Value
	if minimum < 0 || minimum > JSMaxSafeMinor || maximum < minimum || referenceMax < 0 {
		return "capability_required"
	}
	if !c.RegistryRecovery && !c.OffHostIndex && !c.ManualReviewMissingID {
		return "recovery_index_required"
	}
	if reference == "" || int64(len(reference)) > referenceMax {
		return "reference_invalid"
	}
	if amount < 0 {
		return "amount_invalid"
	}
	if amount > maximum || amount > JSMaxSafeMinor {
		return "amount_out_of_range"
	}
	if amount < minimum {
		return "below_minimum_requires_decision"
	}
	return "payable_in_fixture"
}
func (c MerchantCapabilities) CheckExternalCheckout() string {
	if c.Scope != "live_t004_t072" || c.Provider != "platega" || c.Merchant == "" || c.Currency != "RUB" ||
		!c.MinimumMinor.Known || c.MinimumMinor.Value < 100 || !c.MaximumMinor.Known ||
		c.MaximumMinor.Value < c.MinimumMinor.Value || c.MaximumMinor.Value > 100000000 ||
		!c.ReferenceMaxBytes.Known || c.ReferenceMaxBytes.Value < 1 || c.ReferenceMaxBytes.Value > 2048 ||
		!c.RegistryRecovery || !c.ManualReviewMissingID {
		return "merchant_capability_unverified"
	}
	return "verified_external_checkout"
}

type ExpectedPayment struct {
	Provider      string `json:"provider"`
	Merchant      string `json:"merchant"`
	TransactionID string `json:"transaction_id"`
	OrderRef      string `json:"order_ref"`
	OwnerRef      string `json:"owner_ref"`
	Currency      string `json:"currency"`
	AmountMinor   int64  `json:"amount_minor"`
}
type PaymentFact struct {
	ExpectedPayment
	Origin string
	State  string
}

// ClassifyPayment only checks synthetic facts. No money or rights are written.
func ClassifyPayment(expected ExpectedPayment, fact PaymentFact) string {
	if fact.Origin != "verified_status_fixture" && fact.Origin != "verified_webhook_fixture" {
		return "authoritative_fact_required"
	}
	if expected.Provider == "" || expected.Merchant == "" || expected.TransactionID == "" || expected.OrderRef == "" || expected.OwnerRef == "" || expected.AmountMinor < 0 || expected.Currency != "RUB" {
		return "expected_snapshot_required"
	}
	if fact.ExpectedPayment != expected {
		return "payment_mismatch"
	}
	switch fact.State {
	case "paid":
		return "matched_paid_fact"
	case "pending":
		return "pending"
	case "unknown":
		return "unknown_no_new_charge"
	case "refund_confirmed":
		return "matched_refund_fact"
	default:
		return "status_unmapped"
	}
}

// A matching order reference alone cannot guarantee provider create idempotency.
func RetryUnknownCreate() string { return "new_charge_forbidden_until_resolution" }
