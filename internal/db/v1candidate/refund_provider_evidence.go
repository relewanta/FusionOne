package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

// ProviderRefundEvidence reads an authenticated durable webhook by opaque inbox
// ID and independently checks the original transaction at the provider. It
// never initiates a refund and does not invent its completion timestamp.
type ProviderRefundEvidence struct {
	journal  *AttemptJournal
	provider *payment.ExactPlatega
}

func NewProviderRefundEvidence(journal *AttemptJournal, provider *payment.ExactPlatega) (*ProviderRefundEvidence, error) {
	if journal == nil || provider == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &ProviderRefundEvidence{journal: journal, provider: provider}, nil
}

func (s *ProviderRefundEvidence) VerifyRefund(ctx context.Context, attempt AttemptRecord, reference string) (RefundFact, error) {
	if s == nil || !validCatalogID(reference) || attempt.ExternalTx == "" {
		return RefundFact{}, ErrRefundProof
	}
	provider, merchant := s.provider.Scope()
	if provider != attempt.Provider || merchant != attempt.Merchant {
		return RefundFact{}, ErrAttemptScope
	}
	var raw []byte
	var gross int64
	var currency, callbackStatus string
	err := s.journal.drafts.db.QueryRowContext(ctx, `SELECT binding->'refund_observation',amount_minor,currency,status FROM payment_inbox WHERE id=$1 AND provider=$2 AND merchant=$3 AND external_tx=$4 AND origin='webhook' AND status IN ('CHARGEBACKED','PARTIALLY_REFUNDED')`, reference, provider, merchant, attempt.ExternalTx).Scan(&raw, &gross, &currency, &callbackStatus)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return RefundFact{}, ErrRefundProof
	}
	var details struct {
		ID          string `json:"id"`
		Status      string `json:"status"`
		AmountMinor *int64 `json:"amount_minor"`
	}
	basic := len(raw) == 0 || string(raw) == "null"
	if !basic && json.Unmarshal(raw, &details) != nil {
		return RefundFact{}, ErrRefundProof
	}
	if !basic {
		basic = details.ID == "" && details.Status == "" && details.AmountMinor == nil
	}
	if basic {
		if callbackStatus != "CHARGEBACKED" {
			return RefundFact{}, ErrRefundProof
		}
	} else if !validCatalogID(details.ID) || details.Status != "Succeeded" || details.AmountMinor == nil || *details.AmountMinor <= 0 {
		return RefundFact{}, ErrRefundProof
	}
	expected := exactAttemptContext(attempt)
	if gross != expected.AmountMinor || currency != expected.Currency {
		return RefundFact{}, ErrAttemptScope
	}
	status, err := s.provider.Lookup(ctx, expected, attempt.ExternalTx)
	if err != nil || (status.State() != "CHARGEBACKED" && status.State() != "PARTIALLY_REFUNDED") || (callbackStatus == "CHARGEBACKED" && status.State() != "CHARGEBACKED") {
		return RefundFact{}, ErrRefundProof
	}
	bound, verifiedMerchant, transaction, err := status.Values()
	if err != nil || bound != expected || verifiedMerchant != merchant || transaction != attempt.ExternalTx {
		return RefundFact{}, ErrAttemptScope
	}
	if basic {
		// A verified full transaction status proves the original total was returned.
		// Do not fabricate a provider operation ID or completion time. Previously
		// accounted partials require operation-level reconciliation, not another total.
		var prior bool
		if err := s.journal.drafts.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='refund' AND source_ref<>$2)`, attempt.OrderID, refundSource(RefundFact{Provider: provider, Merchant: merchant, ExternalRef: transaction, EvidenceKind: "full_transaction_status"})).Scan(&prior); err != nil {
			return RefundFact{}, err
		}
		if prior {
			return RefundFact{}, ErrRefundResolution
		}
		return RefundFact{Provider: provider, Merchant: merchant, OrderID: attempt.OrderID, OwnerID: attempt.OwnerID, Transaction: transaction, ExternalRef: transaction, EvidenceKind: "full_transaction_status", Reference: reference, Currency: currency, AmountMinor: gross, Confirmed: true}, nil
	}
	completed, err := status.RefundCompletion(details.ID, *details.AmountMinor, currency)
	if callbackStatus == "PARTIALLY_REFUNDED" {
		completed, err = status.VerifiedRefundOperation(details.ID, *details.AmountMinor, currency)
	}
	if err != nil {
		return RefundFact{}, ErrRefundProof
	}
	return RefundFact{Provider: provider, Merchant: merchant, OrderID: attempt.OrderID, OwnerID: attempt.OwnerID, Transaction: transaction, ExternalRef: details.ID, Reference: reference, Currency: currency, AmountMinor: *details.AmountMinor, CompletedAt: completed, Confirmed: true}, nil
}
