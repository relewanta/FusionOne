package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

var ErrPaidTimeRequired = errors.New("authoritative_paid_time_required")
var ErrMoneyResolution = errors.New("money_requires_resolution")

// ServerPaidTime is optional and supplied only by a trusted timestamp resolver.
// An absent provider timestamp is never replaced with receipt or confirmation time.
type ServerPaidTime struct {
	Provider, Merchant, Transaction, Reference string
	PaidAt                                     time.Time
	Known                                      bool
}

func (t ServerPaidTime) valid(provider, merchant, transaction string) bool {
	return t.Known && t.Provider == provider && t.Merchant == merchant && t.Transaction == transaction && !t.PaidAt.IsZero() && safeEvidenceRef.MatchString(t.Reference)
}

type MoneyResult struct {
	InboxID, EventID, OrderID, JobState string
	Duplicate                           bool
}
type MoneyStore struct{ journal *AttemptJournal }

func NewMoneyStore(j *AttemptJournal) (*MoneyStore, error) {
	if j == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &MoneyStore{j}, nil
}

// WebhookConfigured is constructor coherence, not primary/network readiness.
func (m *MoneyStore) WebhookConfigured() bool {
	return m != nil && m.journal != nil && m.journal.drafts != nil && m.journal.drafts.db != nil
}

func observationHash(o payment.Observation) string {
	raw, _ := json.Marshal(o)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func (m *MoneyStore) storeObservation(ctx context.Context, o payment.Observation) (string, time.Time, error) {
	var binding any
	if o.Binding != nil || o.RefundID != "" || o.RefundStatus != "" || o.RefundAmountMinor != nil || o.RefundedAmountMinor != nil || o.RefundableAmountMinor != nil {
		fields := map[string]json.RawMessage{}
		if o.Binding != nil {
			raw, err := json.Marshal(o.Binding)
			if err != nil || json.Unmarshal(raw, &fields) != nil {
				return "", time.Time{}, ErrMoneyResolution
			}
		}
		if o.RefundID != "" || o.RefundStatus != "" || o.RefundAmountMinor != nil || o.RefundedAmountMinor != nil || o.RefundableAmountMinor != nil {
			details, err := json.Marshal(struct {
				ID                    string `json:"id,omitempty"`
				Status                string `json:"status,omitempty"`
				AmountMinor           *int64 `json:"amount_minor,omitempty"`
				RefundedAmountMinor   *int64 `json:"refunded_amount_minor,omitempty"`
				RefundableAmountMinor *int64 `json:"refundable_amount_minor,omitempty"`
			}{o.RefundID, o.RefundStatus, o.RefundAmountMinor, o.RefundedAmountMinor, o.RefundableAmountMinor})
			if err != nil {
				return "", time.Time{}, ErrMoneyResolution
			}
			fields["refund_observation"] = details
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			return "", time.Time{}, ErrMoneyResolution
		}
		binding = string(raw)
	}
	var paid, paidReference any
	if o.PaidAt != nil {
		paid = *o.PaidAt
		paidReference = o.PaidTimeReference
	}
	var id string
	var received time.Time
	err := m.journal.drafts.db.QueryRowContext(ctx, `INSERT INTO payment_inbox(id,provider,merchant,external_tx,status,amount_minor,currency,payload,binding,origin,source_hash,received_at,paid_at,paid_time_reference,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'received') ON CONFLICT(provider,merchant,source_hash) DO UPDATE SET source_hash=EXCLUDED.source_hash RETURNING id,received_at`, uuid.NewString(), o.Provider, o.Merchant, o.Transaction, o.Status, o.AmountMinor, o.Currency, o.Payload, binding, o.Origin, observationHash(o), m.journal.drafts.now().UTC().Truncate(time.Microsecond), paid, paidReference).Scan(&id, &received)
	return id, received.UTC(), err
}

// RecordWebhook ACK is safe only after this commit. No network/vault dependency
// and NO financial event, entitlement or paid status from callback payload alone.
func (m *MoneyStore) RecordWebhook(ctx context.Context, e payment.AuthenticatedWebhook) (string, error) {
	if !m.WebhookConfigured() {
		return "", orderdraft.ErrInvalid
	}
	o, err := e.Values()
	if err != nil {
		return "", err
	}
	id, _, err := m.storeObservation(ctx, o)
	return id, err
}

// CheckOrder performs an owner-requested authenticated provider lookup for the
// stable first attempt belonging to an order. It never creates or replaces an
// invoice. A missing attempt is a successful no-op so draft details remain
// readable and the caller can still return the canonical order view.
func (m *MoneyStore) CheckOrder(ctx context.Context, orderID, owner string, provider CheckoutTransport, timing PaidTimeResolver) error {
	if m == nil || m.journal == nil || !validCatalogID(orderID) || !validCatalogID(owner) || provider == nil {
		return orderdraft.ErrInvalid
	}
	attemptID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:first-public-checkout:"+orderID)).String()
	a, err := m.journal.Read(ctx, attemptID, owner)
	if errors.Is(err, orderdraft.ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.ExternalTx == "" {
		if a.State == "terminal" {
			return nil
		}
		return ErrAttemptResolution
	}
	scope, merchant := provider.Scope()
	if a.Provider != scope || a.Merchant != merchant {
		return ErrAttemptScope
	}
	status, err := provider.Lookup(ctx, exactAttemptContext(a), a.ExternalTx)
	if err != nil {
		return err
	}
	expected, actualMerchant, transaction, err := status.Values()
	if err != nil || expected != exactAttemptContext(a) || actualMerchant != a.Merchant || transaction != a.ExternalTx {
		return ErrAttemptScope
	}
	var paidTime ServerPaidTime
	if status.State() == "CONFIRMED" && timing != nil {
		paidTime, err = timing(ctx, status)
		if err != nil {
			paidTime = ServerPaidTime{}
		}
	}
	_, err = m.RecordVerified(ctx, status, paidTime)
	return err
}

func (m *MoneyStore) markInbox(ctx context.Context, id, state, reason string) error {
	_, err := m.journal.drafts.db.ExecContext(ctx, `UPDATE payment_inbox SET state=$2,safe_error=$3 WHERE id=$1 AND state<>'processed'`, id, state, reason)
	return err
}

// RecordVerified is shared by a verified poll and a webhook-triggered verified
// lookup. ExactStatus cannot be constructed by a public client DTO. The event
// and one fulfillment source commit together; rights are allocated by T025.
func (m *MoneyStore) RecordVerified(ctx context.Context, status payment.ExactStatus, timing ServerPaidTime) (MoneyResult, error) {
	e, merchant, transaction, err := status.Values()
	if err != nil {
		return MoneyResult{}, err
	}
	observation, err := status.Observation()
	if err != nil {
		return MoneyResult{}, err
	}
	if timing.valid("platega", merchant, transaction) {
		at := timing.PaidAt.UTC()
		observation.PaidAt = &at
		observation.PaidTimeReference = timing.Reference
	}
	inbox, received, err := m.storeObservation(ctx, observation)
	if err != nil {
		return MoneyResult{}, err
	}
	out := MoneyResult{InboxID: inbox, OrderID: e.OrderID}
	if operatorPaymentStatus(status.State()) || status.State() == "CHARGEBACKED" {
		c := AttemptCommand{ID: e.AttemptID, OrderID: e.OrderID, OwnerID: e.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: e.SnapshotHash}
		if err = m.journal.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
			if exactAttemptContext(a) != e || a.ExternalTx != transaction || a.State == "terminal" {
				return nil
			}
			_, err := tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view','resolve']
    WHERE id=$1 AND status IN ('pending','creating','unknown')`, a.OrderID)
			return err
		}); err != nil {
			return out, err
		}
	}
	if operatorPaymentStatus(status.State()) {
		return out, m.operatorPaymentCase(ctx, inbox, observation, status.State(), e.OrderID)
	}
	if status.IsSyntheticCancellation() {
		return out, m.recordSyntheticCancellation(ctx, inbox, e, merchant, transaction)
	}
	if status.State() == "CANCELED" {
		return out, m.recordProviderCancellation(ctx, inbox, e, merchant, transaction)
	}
	if status.State() == "PENDING" && e.PaymentMethod != 0 {
		c := AttemptCommand{ID: e.AttemptID, OrderID: e.OrderID, OwnerID: e.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: e.SnapshotHash}
		if err = m.journal.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
			if exactAttemptContext(a) != e || a.ExternalTx != transaction || a.State == "terminal" || a.payURL == "" {
				return nil
			}
			v, err := status.Invoice(a.payURL)
			if err != nil {
				return err
			}
			if a.State == "pending" {
				if v.ExpiresAt.IsZero() || a.InvoiceExpiresAt.Valid && !v.ExpiresAt.Before(a.InvoiceExpiresAt.Time) {
					return nil
				}
				_, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET invoice_expires_at=$2 WHERE id=$1`, a.ID, v.ExpiresAt)
				return err
			}
			return m.journal.recordCreatedLocked(ctx, tx, a, v)
		}); err != nil {
			return out, err
		}
	}
	if status.State() != "CONFIRMED" {
		if err = m.markInbox(ctx, inbox, "ignored", "non_paid_observation"); err != nil {
			return out, err
		}
		return out, nil
	}
	c := AttemptCommand{ID: e.AttemptID, OrderID: e.OrderID, OwnerID: e.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: e.SnapshotHash}
	source := "paid:platega:" + merchant + ":" + transaction
	err = m.journal.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if exactAttemptContext(a) != e || (a.ExternalTx != "" && a.ExternalTx != transaction) {
			return ErrMoneyResolution
		}
		var existing string
		var amount int64
		var currency, orderID, ownerID, attemptID string
		var paid sql.NullTime
		err := tx.QueryRowContext(ctx, `SELECT id,amount_minor,currency,order_id,user_id,attempt_id,paid_at FROM financial_events WHERE source_ref=$1 AND kind='paid'`, source).Scan(&existing, &amount, &currency, &orderID, &ownerID, &attemptID, &paid)
		if err == nil {
			if amount != e.AmountMinor || currency != e.Currency || orderID != e.OrderID || ownerID != e.OwnerID || attemptID != e.AttemptID || (paid.Valid && timing.valid("platega", merchant, transaction) && !paid.Time.Equal(timing.PaidAt)) {
				return ErrMoneyResolution
			}
			out.EventID = existing
			out.Duplicate = true
			if err = tx.QueryRowContext(ctx, `SELECT state FROM fulfillment_jobs WHERE order_id=$1 AND paid_event_id=$2`, e.OrderID, existing).Scan(&out.JobState); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE payment_inbox SET state='processed',safe_error=NULL WHERE id=$1`, inbox)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var occupied bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='paid')`, e.OrderID).Scan(&occupied)
		if err != nil {
			return err
		}
		if occupied {
			return ErrMoneyResolution
		}
		if err = tx.QueryRowContext(ctx, `SELECT MIN(received_at) FROM payment_inbox WHERE provider='platega' AND merchant=$1 AND external_tx=$2 AND status='CONFIRMED' AND amount_minor=$3 AND currency=$4`, merchant, transaction, e.AmountMinor, e.Currency).Scan(&received); err != nil {
			return err
		}
		var confirmedAt time.Time
		if err = tx.QueryRowContext(ctx, `SELECT MIN(received_at) FROM payment_inbox WHERE provider='platega' AND merchant=$1 AND external_tx=$2 AND status='CONFIRMED' AND amount_minor=$3 AND currency=$4 AND origin='poll' AND binding->>'attempt_id'=$5`, merchant, transaction, e.AmountMinor, e.Currency, e.AttemptID).Scan(&confirmedAt); err != nil {
			return err
		}
		now := m.journal.drafts.now().UTC().Truncate(time.Microsecond)
		var paidAt time.Time
		var paidValue any
		if timing.valid("platega", merchant, transaction) {
			paidAt = timing.PaidAt.UTC()
			paidValue = paidAt
		}
		out.EventID = uuid.NewString()
		proof, _ := json.Marshal(struct{ Provider, Merchant, Transaction, SnapshotHash, TimestampReference string }{"platega", merchant, transaction, e.SnapshotHash, timing.Reference})
		_, err = tx.ExecContext(ctx, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at,payment_confirmed_at) VALUES($1,$2,$3,$4,'paid',$5,$6,$7,$8,'verified_provider_poll',$9,$10,$11,$12)`, out.EventID, e.OrderID, e.OwnerID, e.AttemptID, e.AmountMinor, e.Currency, source, string(proof), paidValue, received, now, confirmedAt)
		if err != nil {
			return err
		}
		var orderState string
		err = tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE user_id=$1 AND id=$2`, e.OwnerID, e.OrderID).Scan(&orderState)
		if err != nil {
			return err
		}
		var currentCreated time.Time
		var currentKind string
		if err = tx.QueryRowContext(ctx, `SELECT created_at,kind FROM orders WHERE user_id=$1 AND id=$2`, e.OwnerID, e.OrderID).Scan(&currentCreated, &currentKind); err != nil {
			return err
		}
		out.JobState = "pending"
		promoValid, err := consumePromo(ctx, tx, a, out.EventID, paidAt, confirmedAt, now)
		if err != nil {
			return err
		}
		if !promoValid {
			out.JobState = "resolution_required"
		}
		if paidAt.IsZero() {
			q, e := orderdraft.Restore(a.Prepared.UnverifiedServerContext().Snapshot, a.SnapshotHash)
			if e != nil {
				return e
			}
			if q.Snapshot().Kind == "device_extension" {
				b := q.Snapshot().Addon
				if b == nil || !entitlement.PaymentWithin(paidAt, confirmedAt, a.CreatedAt, b.QuotedAt, b.ValidUntil) {
					out.JobState = "resolution_required"
				}
			}
		}
		if orderState == "refunded" || orderState == "resolution_required" || (a.State == "terminal" && (a.ExternalTx == "" || a.ProviderStatus == "synthetic_canceled")) {
			out.JobState = "resolution_required"
		}
		// A later order represents a newer user intent. A late payment for this
		// earlier order must not silently apply after that newer order was paid.
		// Keep the money fact and fulfillment job durable for a refund/review.
		var newerPaid bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(
		 SELECT 1 FROM orders newer
		 JOIN financial_events paid ON paid.order_id=newer.id AND paid.user_id=newer.user_id AND paid.kind='paid'
		 WHERE newer.user_id=$1 AND (newer.created_at,newer.id)>($3,$2)
		 AND COALESCE((SELECT sum(refund.amount_minor) FROM financial_events refund
		   WHERE refund.order_id=newer.id AND refund.user_id=newer.user_id AND refund.kind='refund'),0)<paid.amount_minor
		)`, e.OwnerID, e.OrderID, currentCreated).Scan(&newerPaid); err != nil {
			return err
		}
		if newerPaid {
			out.JobState = "resolution_required"
		}
		// If this late payment races a newer open invoice, exact frozen terms
		// decide whether the older payment fulfills the intent and makes the
		// newer invoice redundant, or needs review while leaving that invoice
		// untouched. A payment already referred for review cannot supersede a
		// valid open invoice. The account lock serializes the decision.
		var newerOrder, newerHash, newerKind, newerCurrency string
		var newerAmount int64
		if !newerPaid && out.JobState == "pending" {
			err = tx.QueryRowContext(ctx, `SELECT o.id,o.snapshot_hash,o.kind,o.amount_minor,o.currency
			 FROM orders o JOIN payment_attempts p ON p.order_id=o.id AND p.user_id=o.user_id
			 WHERE o.user_id=$1 AND (o.created_at,o.id)>($3,$2) AND p.state IN ('creating','unknown','pending') AND p.superseded_at IS NULL
			 AND (o.payment_method=0 OR (p.state='pending' AND p.payment_url IS NOT NULL))
			 ORDER BY o.created_at,o.id LIMIT 1 FOR UPDATE OF o,p`, e.OwnerID, e.OrderID, currentCreated).
				Scan(&newerOrder, &newerHash, &newerKind, &newerAmount, &newerCurrency)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				if newerHash == a.SnapshotHash && newerKind == currentKind && newerAmount == e.AmountMinor && newerCurrency == e.Currency {
					_, err = tx.ExecContext(ctx, `UPDATE orders SET status='resolution_required',allowed_actions=ARRAY['view'] WHERE id=$1 AND user_id=$2 AND status IN ('creating','unknown','pending')`, newerOrder, e.OwnerID)
					if err != nil {
						return err
					}
					body, _ := json.Marshal(map[string]string{"order_id": newerOrder, "paid_order_id": e.OrderID, "paid_event_id": out.EventID, "reason": "matching_newer_invoice_no_longer_needed"})
					audit := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:superseded-payment-order:"+newerOrder+":"+out.EventID)).String()
					if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'verified_platega','matching_newer_invoice_no_longer_needed','payment_order_superseded',$2,$3) ON CONFLICT(id) DO NOTHING`, audit, string(body), now); err != nil {
						return err
					}
				} else {
					out.JobState = "resolution_required"
				}
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$5)`, e.OrderID, e.OwnerID, out.EventID, out.JobState, now)
		if err != nil {
			return err
		}
		if a.State != "terminal" {
			_, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',external_tx=$2,provider_status='confirmed',last_checked_at=$3 WHERE id=$1`, a.ID, transaction, now)
			if err != nil {
				return err
			}
		}
		if err = m.journal.replaceEarlierInvoices(ctx, tx, a); err != nil {
			return err
		}
		next := "paid"
		if out.JobState == "resolution_required" {
			next = "resolution_required"
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status=$2,allowed_actions=ARRAY['view','refund_request'] WHERE id=$1 AND status NOT IN ('refunded','fulfilled')`, e.OrderID, next)
		if err != nil {
			return err
		}
		if out.JobState == "resolution_required" {
			body, _ := json.Marshal(map[string]any{
				"order_id": e.OrderID, "paid_event_id": out.EventID,
				"reason":      "payment_requires_refund_or_manual_resolution",
				"responsible": "billing_support", "due_at": now.Add(24 * time.Hour).UTC(),
			})
			audit := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:payment-resolution:"+out.EventID)).String()
			if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'verified_platega','payment_requires_refund_or_manual_resolution','payment_resolution_required',$2,$3) ON CONFLICT(id) DO NOTHING`, audit, string(body), now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE payment_inbox SET state='resolution_required',safe_error='payment_requires_refund_or_manual_resolution' WHERE id=$1`, inbox)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE payment_inbox SET state='processed',safe_error=NULL WHERE id=$1`, inbox)
		}
		return err
	})
	if err != nil {
		out.EventID = ""
		out.JobState = ""
		state, reason := "resolution_required", "proof_or_binding_requires_resolution"
		if errors.Is(err, ErrPaidTimeRequired) {
			state, reason = "awaiting_time", "authoritative_paid_time_required"
		}
		if saved := m.markInbox(ctx, inbox, state, reason); saved != nil {
			return out, saved
		}
		return out, err
	}
	return out, nil
}

// A verified Platega cancellation releases the account-level checkout fence,
// but it is not proof that the provider can never later confirm the same
// transaction. Keep the immutable binding and periodically reconcile it.
func (m *MoneyStore) recordProviderCancellation(ctx context.Context, inbox string, e payment.ExactContext, merchant, transaction string) error {
	c := AttemptCommand{ID: e.AttemptID, OrderID: e.OrderID, OwnerID: e.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: e.SnapshotHash}
	return m.journal.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if exactAttemptContext(a) != e || (a.ExternalTx != "" && a.ExternalTx != transaction) {
			return ErrMoneyResolution
		}
		var paid bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE attempt_id=$1 AND kind='paid')`, a.ID).Scan(&paid); err != nil {
			return err
		}
		if paid {
			_, err := tx.ExecContext(ctx, `UPDATE payment_inbox SET state='ignored',safe_error='paid_order_preserved' WHERE id=$1`, inbox)
			return err
		}
		if a.State == "terminal" {
			if a.ProviderStatus != "provider_canceled" {
				return ErrMoneyResolution
			}
			now := m.journal.drafts.now().UTC().Truncate(time.Microsecond)
			if _, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET last_checked_at=$2,reconcile_after=$3 WHERE id=$1 AND state='terminal' AND provider_status='provider_canceled'`, a.ID, now, now.Add(24*time.Hour)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE payment_inbox SET state='processed',safe_error=NULL WHERE id=$1`, inbox)
			return err
		}
		if (a.State != "pending" && a.State != "unknown") || a.ExternalTx != transaction {
			return ErrMoneyResolution
		}
		now := m.journal.drafts.now().UTC().Truncate(time.Microsecond)
		evidence, err := json.Marshal(map[string]string{"kind": "verified_provider_cancellation", "inbox_id": inbox, "provider": "platega", "merchant": merchant, "transaction": transaction})
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',provider_status='provider_canceled',last_evidence=$2,last_checked_at=$3,reconcile_after=$4 WHERE id=$1 AND state IN ('pending','unknown') AND external_tx=$5`, a.ID, string(evidence), now, now.Add(24*time.Hour), transaction)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return ErrMoneyResolution
		}
		orderResult, err := tx.ExecContext(ctx, `UPDATE orders SET status='cancelled',allowed_actions=ARRAY['view'] WHERE id=$1 AND status IN ('pending','unknown','resolution_required')`, a.OrderID)
		if err != nil {
			return err
		}
		if count, err := orderResult.RowsAffected(); err != nil || count != 1 {
			return ErrMoneyResolution
		}
		_, err = tx.ExecContext(ctx, `UPDATE payment_inbox SET state='processed',safe_error=NULL WHERE id=$1`, inbox)
		return err
	})
}

type PaidTimeResolver func(context.Context, payment.ExactStatus) (ServerPaidTime, error)

func (m *MoneyStore) recordSyntheticCancellation(ctx context.Context, inbox string, e payment.ExactContext, merchant, transaction string) error {
	c := AttemptCommand{ID: e.AttemptID, OrderID: e.OrderID, OwnerID: e.OwnerID, Provider: "platega", Merchant: merchant, SnapshotHash: e.SnapshotHash}
	return m.journal.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if exactAttemptContext(a) != e || a.ExternalTx != transaction {
			return ErrMoneyResolution
		}
		var synthetic, paid bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finance_test_orders WHERE order_id=$1),
			EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='paid')`, a.OrderID).Scan(&synthetic, &paid); err != nil {
			return err
		}
		if !synthetic {
			return ErrMoneyResolution
		}
		if paid {
			_, err := tx.ExecContext(ctx, `UPDATE payment_inbox SET state='ignored',safe_error='paid_order_preserved' WHERE id=$1`, inbox)
			return err
		}
		if a.State != "terminal" {
			result, err := tx.ExecContext(ctx, `UPDATE orders SET status='cancelled',allowed_actions=ARRAY['view']
				WHERE id=$1 AND status IN ('creating','unknown','pending')`, a.OrderID)
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil || count != 1 {
				return ErrMoneyResolution
			}
			evidence, err := json.Marshal(map[string]string{"kind": "verified_synthetic_cancellation", "inbox_id": inbox})
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',provider_status='synthetic_canceled',
				last_evidence=$2,last_checked_at=$3 WHERE id=$1`, a.ID, string(evidence), m.journal.drafts.now()); err != nil {
				return err
			}
		} else if a.ProviderStatus != "synthetic_canceled" {
			return ErrMoneyResolution
		}
		_, err := tx.ExecContext(ctx, `UPDATE payment_inbox SET state='processed',safe_error=NULL WHERE id=$1`, inbox)
		return err
	})
}

// ProcessInbox uses current authenticated GET facts. A forged/mismatched signal
// cannot mint rights. Missing binding/paid time remains durable for resolution.
func (m *MoneyStore) ProcessInbox(ctx context.Context, id string, provider *payment.ExactPlatega, resolver PaidTimeResolver) (MoneyResult, error) {
	if !validCatalogID(id) || provider == nil {
		return MoneyResult{}, orderdraft.ErrInvalid
	}
	var o payment.Observation
	var state string
	err := m.journal.drafts.db.QueryRowContext(ctx, `SELECT provider,merchant,external_tx,status,amount_minor,currency,payload,origin,state FROM payment_inbox WHERE id=$1`, id).Scan(&o.Provider, &o.Merchant, &o.Transaction, &o.Status, &o.AmountMinor, &o.Currency, &o.Payload, &o.Origin, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return MoneyResult{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return MoneyResult{}, err
	}
	out := MoneyResult{InboxID: id}
	scope, merchant := provider.Scope()
	if o.Provider != scope || o.Merchant != merchant {
		return out, ErrAttemptScope
	}
	if state == "processed" {
		err = m.journal.drafts.db.QueryRowContext(ctx, `SELECT f.id,f.order_id,j.state FROM financial_events f JOIN fulfillment_jobs j ON j.paid_event_id=f.id WHERE f.source_ref=$1 AND f.kind='paid'`, "paid:platega:"+merchant+":"+o.Transaction).Scan(&out.EventID, &out.OrderID, &out.JobState)
		if err == nil {
			out.Duplicate = true
		}
		return out, err
	}
	a, err := scanAttempt(m.journal.drafts.db.QueryRowContext(ctx, attemptSelect+` WHERE provider=$1 AND merchant=$2 AND external_tx=$3`, scope, merchant, o.Transaction))
	if errors.Is(err, orderdraft.ErrUnavailable) && o.Payload != "" {
		reference, inspectErr := provider.InspectReference(o.Payload)
		if inspectErr == nil {
			a, err = m.journal.Read(ctx, reference.AttemptID, reference.OwnerID)
			if err == nil && exactAttemptContext(a) != reference {
				err = ErrAttemptScope
			}
		}
	}
	if err != nil {
		_ = m.markInbox(ctx, id, "resolution_required", "binding_unverified")
		return out, ErrMoneyResolution
	}
	expected := exactAttemptContext(a)
	if a.Provider != scope || a.Merchant != merchant || expected.AmountMinor != o.AmountMinor || expected.Currency != o.Currency {
		_ = m.markInbox(ctx, id, "resolution_required", "scope_or_amount_mismatch")
		return out, ErrMoneyResolution
	}
	status, err := provider.Lookup(ctx, expected, o.Transaction)
	if err != nil {
		return out, err
	}
	if o.Status == "CHARGEBACKED" && status.State() != "CHARGEBACKED" {
		if err = m.markInbox(ctx, id, "resolution_required", "refund_status_mismatch"); err != nil {
			return out, err
		}
		return out, ErrMoneyResolution
	}
	var timing ServerPaidTime
	if resolver != nil && status.State() == "CONFIRMED" {
		timing, err = resolver(ctx, status)
		if err != nil {
			timing = ServerPaidTime{}
		}
	}
	result, err := m.RecordVerified(ctx, status, timing)
	if err != nil {
		if errors.Is(err, ErrPaidTimeRequired) {
			_ = m.markInbox(ctx, id, "awaiting_time", "authoritative_paid_time_required")
		} else if errors.Is(err, ErrMoneyResolution) {
			_ = m.markInbox(ctx, id, "resolution_required", "verified_source_requires_resolution")
		}
		return result, err
	}
	if operatorPaymentStatus(o.Status) || operatorPaymentStatus(status.State()) {
		return result, m.operatorPaymentCase(ctx, id, o, status.State(), expected.OrderID)
	}
	if result.EventID != "" {
		if err = m.markInbox(ctx, id, "processed", ""); err != nil {
			return result, err
		}
	}
	if result.EventID == "" && status.State() == o.Status && status.State() == "CHARGEBACKED" {
		if err = m.markInbox(ctx, id, "resolution_required", "refund_confirmation_required"); err != nil {
			return result, err
		}
	} else if result.EventID == "" && status.State() == o.Status && status.State() == "CANCELED" {
		if err = m.markInbox(ctx, id, "ignored", "non_paid_observation"); err != nil {
			return result, err
		}
	}
	// Non-paid facts are retained without mutating existing paid/refunded state.
	return result, nil
}

func operatorPaymentStatus(status string) bool {
	return status == "DISPUTED" || status == "PARTIALLY_REFUNDED"
}

// Preserve authenticated evidence without inventing money movement or a rights
// correction. Lookup has verified merchant/amount/currency/signed order binding.
func (m *MoneyStore) operatorPaymentCase(ctx context.Context, id string, o payment.Observation, current, order string) error {
	tx, err := m.journal.drafts.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	body, err := json.Marshal(struct {
		InboxID        string `json:"inbox_id"`
		OrderID        string `json:"order_id"`
		Status         string `json:"callback_status"`
		VerifiedStatus string `json:"verified_status"`
	}{id, order, o.Status, current})
	if err != nil {
		return err
	}
	audit := uuid.NewSHA1(uuid.NameSpaceOID, []byte("platega:operator-observation:"+id)).String()
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'verified_platega','provider_case_requires_review','payment_provider_case',$2,$3) ON CONFLICT(id) DO NOTHING`, audit, string(body), m.journal.drafts.now().UTC()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE payment_inbox SET state='resolution_required',safe_error='provider_case_requires_review' WHERE id=$1 AND state<>'processed'`, id); err != nil {
		return err
	}
	return tx.Commit()
}
