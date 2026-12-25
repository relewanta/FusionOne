package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

var ErrActivePurchase = errors.New("active_purchase_requires_resolution")
var ErrCheckoutInProgress = errors.New("checkout_in_progress")
var ErrAttemptScope = errors.New("attempt_scope_mismatch")
var ErrNoChargeProof = errors.New("authoritative_no_charge_proof_required")
var ErrAttemptResolution = errors.New("attempt_requires_resolution")
var ErrProviderRejected = errors.New("provider_rejected")

// Only the future verified server adapter can supply provider facts. These are
// NOT client DTOs, and a bare HTTP400 or missing invoice is not no-charge proof.
type NoChargeFact struct {
	Provider, Merchant, OrderID, OwnerID, AttemptID, SnapshotHash, Currency, Reference, Origin string
	AmountMinor                                                                                int64
	Confirmed                                                                                  bool
}
type AttemptCommand struct{ ID, OrderID, OwnerID, Provider, Merchant, SnapshotHash string }
type AttemptRecord struct {
	AttemptCommand
	State, ExternalTx, ProviderStatus string
	CreatedAt                         time.Time
	SupersededAt, InvoiceExpiresAt    sql.NullTime
	Prepared                          recovery.Prepared
	Fresh                             bool
	payURL                            string
}
type AttemptJournal struct{ drafts *DraftStore }

func NewAttemptJournal(drafts *DraftStore) (*AttemptJournal, error) {
	if drafts == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &AttemptJournal{drafts}, nil
}

const attemptSelect = `SELECT id,order_id,user_id,provider,merchant,state,external_tx,provider_status,created_at,recovery_context,payment_url,superseded_at,invoice_expires_at FROM payment_attempts`

func scanAttempt(row catalogScanner) (AttemptRecord, error) {
	var a AttemptRecord
	var external, status, payURL sql.NullString
	var raw []byte
	err := row.Scan(&a.ID, &a.OrderID, &a.OwnerID, &a.Provider, &a.Merchant, &a.State, &external, &status, &a.CreatedAt, &raw, &payURL, &a.SupersededAt, &a.InvoiceExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, orderdraft.ErrUnavailable
	}
	if err != nil {
		return a, err
	}
	a.payURL = payURL.String
	a.ExternalTx = external.String
	a.ProviderStatus = status.String
	a.CreatedAt = a.CreatedAt.UTC()
	a.Prepared, err = recovery.RestorePreparedFromServerDB(raw, a.OrderID, a.OwnerID, orderdraft.VerifyRecoverySnapshot)
	if err != nil {
		return AttemptRecord{}, err
	}
	a.SnapshotHash = a.Prepared.UnverifiedServerContext().SnapshotHash
	return a, nil
}
func validAttemptCommand(c AttemptCommand) bool {
	return validCatalogID(c.ID) && validCatalogID(c.OrderID) && validCatalogID(c.OwnerID) && c.Provider != "" && len(c.Provider) <= 128 && c.Merchant != "" && len(c.Merchant) <= 128 && len(c.SnapshotHash) == 64
}
func (j *AttemptJournal) Read(ctx context.Context, id, owner string) (AttemptRecord, error) {
	if !validCatalogID(id) || !validCatalogID(owner) {
		return AttemptRecord{}, orderdraft.ErrInvalid
	}
	return scanAttempt(j.drafts.db.QueryRowContext(ctx, attemptSelect+` WHERE id=$1 AND user_id=$2`, id, owner))
}
func (j *AttemptJournal) ActiveForOwner(ctx context.Context, owner string) (AttemptRecord, error) {
	if !validCatalogID(owner) {
		return AttemptRecord{}, orderdraft.ErrInvalid
	}
	return scanAttempt(j.drafts.db.QueryRowContext(ctx, attemptSelect+` WHERE user_id=$1 AND state IN ('creating','unknown','pending') AND superseded_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 1`, owner))
}
func sameAttempt(a AttemptRecord, c AttemptCommand) bool { return a.AttemptCommand == c }

// Claim commits the attempt before any external request. One account row lock
// serializes all draft/attempt selections; the order index additionally forbids
// parallel unresolved attempts per order. Existing attempts are NEVER replaced.
func (j *AttemptJournal) Claim(ctx context.Context, c AttemptCommand) (AttemptRecord, error) {
	if !validAttemptCommand(c) {
		return AttemptRecord{}, orderdraft.ErrInvalid
	}
	tx, err := j.drafts.db.BeginTx(ctx, nil)
	if err != nil {
		return AttemptRecord{}, err
	}
	defer tx.Rollback()
	if err = inboundSaleLock(ctx, tx); err != nil {
		return AttemptRecord{}, err
	}
	if _, err = j.drafts.consentVersion(ctx, tx, c.OwnerID); err != nil {
		return AttemptRecord{}, err
	}
	var revision int64
	var state string
	var email sql.NullString
	var telegram sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT revision,access_state,verified_email,telegram_id FROM users WHERE id=$1 FOR UPDATE`, c.OwnerID).Scan(&revision, &state, &email, &telegram)
	if errors.Is(err, sql.ErrNoRows) {
		return AttemptRecord{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return AttemptRecord{}, err
	}
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID))
	if err != nil {
		return AttemptRecord{}, err
	}
	if d.Quote.Hash() != c.SnapshotHash {
		return AttemptRecord{}, orderdraft.ErrSelectionChanged
	}
	old, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err == nil {
		if !sameAttempt(old, c) {
			return AttemptRecord{}, ErrAttemptScope
		}
		return old, nil
	}
	if !errors.Is(err, orderdraft.ErrUnavailable) {
		return AttemptRecord{}, err
	}
	var occupied bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_attempts WHERE id=$1)`, c.ID).Scan(&occupied)
	if err != nil {
		return AttemptRecord{}, err
	}
	if occupied {
		return AttemptRecord{}, orderdraft.ErrUnavailable
	}
	var active bool
	now := j.drafts.now().UTC().Truncate(time.Microsecond)
	if d.PaymentMethod == 0 {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_attempts WHERE user_id=$1
   AND state IN ('creating','unknown','pending') AND superseded_at IS NULL)`, c.OwnerID).Scan(&active)
	} else {
		// A stale dispatch may have reached the provider. Preserve it as unknown
		// and keep its order and recovery evidence when admitting a distinct intent.
		_, err = tx.ExecContext(ctx, `WITH stale AS (
    UPDATE payment_attempts SET state='unknown',provider_status='ambiguous'
    WHERE user_id=$1 AND state='creating' AND created_at<=$2 RETURNING order_id)
   UPDATE orders SET status='unknown',allowed_actions=ARRAY['view','resolve']
   FROM stale WHERE id=stale.order_id AND status='creating'`, c.OwnerID, now.Add(-checkoutDispatchWindow))
		if err == nil {
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payment_attempts WHERE user_id=$1
    AND (state='creating' OR (state='unknown' AND provider_status='observed_unverified' AND created_at>$2)))`, c.OwnerID, now.Add(-checkoutDispatchWindow)).Scan(&active)
		}
	}
	if err != nil {
		return AttemptRecord{}, err
	}
	if active {
		if d.PaymentMethod != 0 {
			return AttemptRecord{}, ErrCheckoutInProgress
		}
		return AttemptRecord{}, ErrActivePurchase
	}
	if state != "enabled" || d.Status != "draft" {
		return AttemptRecord{}, orderdraft.ErrUnavailable
	}
	if revision != d.AccountRevision {
		return AttemptRecord{}, orderdraft.ErrAccountChanged
	}
	if !now.Before(d.ValidUntil) {
		return AttemptRecord{}, orderdraft.ErrExpired
	}
	q := d.Quote.Snapshot()
	if _, _, err = requireSalesOpen(ctx, tx, q.Kind); err != nil {
		return AttemptRecord{}, err
	}
	if err = promoClaimAllowed(ctx, tx, c.OrderID, c.OwnerID, d.Quote); err != nil {
		return AttemptRecord{}, err
	}
	if err = quoteSaleSafety(ctx, tx, c.OwnerID, d.Quote, now); err != nil {
		return AttemptRecord{}, err
	}
	prepared, err := recovery.NewPreparedFromServer(c.OwnerID, recovery.ServerContext{Version: 1, OrderID: c.OrderID, OwnerID: c.OwnerID, Kind: q.Kind, AccountRevision: d.AccountRevision, PaymentMethod: d.PaymentMethod, Quantity: q.Units, AmountMinor: q.AmountMinor, Currency: q.Currency, SnapshotVersion: 1, SnapshotHash: d.Quote.Hash(), Snapshot: d.Quote.Bytes(), Mapping: recovery.Mapping{UserID: c.OwnerID, VerifiedEmail: email.String, TelegramID: telegram.Int64}, CreatedAt: d.CreatedAt, ValidUntil: d.ValidUntil, DataPolicyRef: j.drafts.policy.DataPolicyRef}, orderdraft.VerifyRecoverySnapshot)
	if err != nil {
		return AttemptRecord{}, err
	}
	raw, _ := json.Marshal(prepared.UnverifiedServerContext())
	result, err := tx.ExecContext(ctx, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,created_at,recovery_context) VALUES($1,$2,$3,$4,$5,'creating',$6,$7) ON CONFLICT(id) DO NOTHING`, c.ID, c.OrderID, c.OwnerID, c.Provider, c.Merchant, now, string(raw))
	if err != nil {
		return AttemptRecord{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return AttemptRecord{}, err
	}
	if count != 1 {
		return AttemptRecord{}, orderdraft.ErrUnavailable
	}
	_, err = tx.ExecContext(ctx, `UPDATE orders SET status='creating',allowed_actions=ARRAY['view','resolve'] WHERE id=$1`, c.OrderID)
	if err != nil {
		return AttemptRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptRecord{}, err
	}
	return AttemptRecord{AttemptCommand: c, State: "creating", CreatedAt: now, Prepared: prepared, Fresh: true}, nil
}

// locked follows the SAME account→order→attempt lock order as Claim/settlement.
func (j *AttemptJournal) locked(ctx context.Context, c AttemptCommand, fn func(*sql.Tx, AttemptRecord) error) error {
	if !validAttemptCommand(c) {
		return orderdraft.ErrInvalid
	}
	tx, err := j.drafts.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = inboundSaleLock(ctx, tx); err != nil {
		return err
	}
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, c.OwnerID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return orderdraft.ErrUnavailable
	}
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM orders WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.OrderID, c.OwnerID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return orderdraft.ErrUnavailable
	}
	if err != nil {
		return err
	}
	a, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+` WHERE id=$1 AND user_id=$2 FOR UPDATE`, c.ID, c.OwnerID))
	if err != nil {
		return err
	}
	if !sameAttempt(a, c) {
		return ErrAttemptScope
	}
	if err = fn(tx, a); err != nil {
		return err
	}
	return tx.Commit()
}
func (j *AttemptJournal) MarkUnknown(ctx context.Context, c AttemptCommand) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if a.State == "terminal" || a.State == "pending" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='unknown',provider_status='ambiguous',last_checked_at=$2 WHERE id=$1`, c.ID, j.drafts.now())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status='unknown',allowed_actions=ARRAY['view','resolve'] WHERE id=$1 AND status IN ('creating','unknown')`, c.OrderID)
		return err
	})
}

func (AttemptRecord) String() string   { return "[private payment attempt]" }
func (AttemptRecord) GoString() string { return "[private payment attempt]" }
func validPrivatePayURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && len(value) <= 8192
}

var safeEvidenceRef = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,160}$`)

func factMatches(a AttemptRecord, f NoChargeFact) bool {
	v := a.Prepared.UnverifiedServerContext()
	return f.Confirmed && safeEvidenceRef.MatchString(f.Reference) && (f.Origin == "verified_create_rejection" || f.Origin == "verified_registry") && f.Provider == a.Provider && f.Merchant == a.Merchant && f.OrderID == a.OrderID && f.OwnerID == a.OwnerID && f.AttemptID == a.ID && f.SnapshotHash == a.SnapshotHash && f.AmountMinor == v.AmountMinor && f.Currency == v.Currency
}
func (j *AttemptJournal) MarkRejected(ctx context.Context, c AttemptCommand, f NoChargeFact) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error { return j.markRejectedLocked(ctx, tx, a, f) })
}
func (j *AttemptJournal) markRejectedLocked(ctx context.Context, tx *sql.Tx, a AttemptRecord, f NoChargeFact) error {
	if !factMatches(a, f) {
		return ErrNoChargeProof
	}
	var paid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='paid')`, a.OrderID).Scan(&paid); err != nil {
		return err
	}
	if paid {
		return ErrAttemptResolution
	}
	if a.State == "terminal" {
		if a.ProviderStatus == "definite_no_charge" && a.ExternalTx == "" {
			return nil
		}
		return ErrAttemptResolution
	}
	if a.ExternalTx != "" || a.State == "pending" {
		return ErrAttemptResolution
	}
	raw, _ := json.Marshal(f)
	_, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',provider_status='definite_no_charge',last_evidence=$2,last_checked_at=$3 WHERE id=$1`, a.ID, string(raw), j.drafts.now())
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='draft',allowed_actions=ARRAY['pay','view'] WHERE id=$1 AND status IN ('creating','unknown')`, a.OrderID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrAttemptResolution
	}
	return nil
}

// RecordCreated is called ONLY after Guard's durable transaction supplement.
// Receipt/provider authenticity belongs to the trusted transport gate, never a
// public DTO. This method verifies its exact immutable quote/merchant binding.
func (j *AttemptJournal) RecordCreated(ctx context.Context, c AttemptCommand, v recovery.Invoice) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error { return j.recordCreatedLocked(ctx, tx, a, v) })
}

// A new ordinary checkout follows the provider's recorded invoice deadline.
// Legacy orders and discounted purchases also retain their local validity cap.
func invoiceDeadline(quoteUntil, providerUntil time.Time, providerWindow bool) time.Time {
	if providerUntil.IsZero() || !providerWindow && quoteUntil.Before(providerUntil) {
		return quoteUntil
	}
	return providerUntil.UTC()
}

func (j *AttemptJournal) recordCreatedLocked(ctx context.Context, tx *sql.Tx, a AttemptRecord, v recovery.Invoice) error {
	q := a.Prepared.UnverifiedServerContext()
	if !validPrivatePayURL(v.PayURL) || v.Provider != a.Provider || v.Merchant != a.Merchant || v.OrderID != a.OrderID || v.OwnerID != a.OwnerID || v.SnapshotHash != a.SnapshotHash || v.AmountMinor != q.AmountMinor || v.Currency != q.Currency || (v.ExternalTx == "" || len(v.ExternalTx) > 1024 || strings.ContainsAny(v.ExternalTx, "\r\n")) {
		return ErrAttemptScope
	}
	if (a.payURL != "" && a.payURL != v.PayURL) || (a.ExternalTx != "" && a.ExternalTx != v.ExternalTx) {
		return ErrAttemptResolution
	}
	if a.State == "terminal" {
		if a.ExternalTx == v.ExternalTx {
			return nil
		}
		return ErrAttemptResolution
	}
	var expires any
	if !v.ExpiresAt.IsZero() {
		expires = v.ExpiresAt.UTC()
	}
	_, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='pending',external_tx=$2,provider_status='created',last_checked_at=$3,
  payment_url=$4,invoice_expires_at=LEAST(invoice_expires_at,$5::timestamptz) WHERE id=$1`,
		a.ID, v.ExternalTx, j.drafts.now(), v.PayURL, expires)
	if err != nil {
		return err
	}
	var discounted bool
	err = tx.QueryRowContext(ctx, `UPDATE orders SET status='pending',allowed_actions=ARRAY['resume','view','resolve']
  WHERE id=$1 AND status IN ('creating','unknown','pending') RETURNING snapshot ? 'discount'`, a.OrderID).Scan(&discounted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	providerUntil := v.ExpiresAt
	if a.InvoiceExpiresAt.Valid && (providerUntil.IsZero() || a.InvoiceExpiresAt.Time.Before(providerUntil)) {
		providerUntil = a.InvoiceExpiresAt.Time
	}
	until := invoiceDeadline(q.ValidUntil, providerUntil, q.PaymentMethod != 0 && !discounted)
	if !j.drafts.now().Before(until) {
		return nil
	}

	return j.replaceEarlierInvoices(ctx, tx, a)
}

func (j *AttemptJournal) replaceEarlierInvoices(ctx context.Context, tx *sql.Tx, a AttemptRecord) error {
	if a.Prepared.UnverifiedServerContext().PaymentMethod == 0 || a.SupersededAt.Valid {
		return nil
	}
	// An earlier dispatch can recover after a newer invoice. Mark it hidden
	// before it is ever advertised as the current invoice.
	_, err := tx.ExecContext(ctx, `UPDATE payment_attempts p SET superseded_at=$3
  FROM orders old, orders newer WHERE old.id=p.order_id AND newer.id=$1 AND old.user_id=$2
  AND old.kind='ordinary_period' AND (old.created_at,old.id)<(newer.created_at,newer.id)
  AND p.state IN ('creating','unknown','pending') AND p.superseded_at IS NULL`,
		a.OrderID, a.OwnerID, j.drafts.now())
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE payment_attempts p SET superseded_at=$3
  WHERE p.id=$1 AND p.user_id=$2 AND p.superseded_at IS NULL AND EXISTS(
   SELECT 1 FROM orders old JOIN orders newer ON newer.user_id=old.user_id
   JOIN payment_attempts n ON n.order_id=newer.id
   WHERE old.id=p.order_id AND newer.payment_method<>0 AND (newer.created_at,newer.id)>(old.created_at,old.id)
   AND (n.payment_url IS NOT NULL AND n.state IN ('pending','terminal') OR n.provider_status='confirmed'))`,
		a.ID, a.OwnerID, j.drafts.now())
	return err
}

// Abandon only stops a UI interaction. No financial state/obligation is removed.
func (j *AttemptJournal) Abandon(ctx context.Context, id, owner string) (AttemptRecord, error) {
	return j.Read(ctx, id, owner)
}

// RecordObserved keeps an authenticated create-channel observation before status
// lookup. It is NOT a verified payment/owner fact and exposes no URL in unknown.
func (j *AttemptJournal) RecordObserved(ctx context.Context, c AttemptCommand, transaction, payURL string, expiresAt time.Time) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if transaction == "" || len(transaction) > 1024 || strings.ContainsAny(transaction, "\r\n") || !validPrivatePayURL(payURL) {
			return ErrAttemptScope
		}
		if (a.ExternalTx != "" && a.ExternalTx != transaction) || (a.payURL != "" && a.payURL != payURL) {
			return ErrAttemptResolution
		}
		if a.State == "pending" || a.State == "terminal" {
			if a.ExternalTx == transaction {
				return nil
			}
			return ErrAttemptResolution
		}
		var expiry any
		if !expiresAt.IsZero() {
			expiry = expiresAt.UTC()
		}
		_, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='unknown',external_tx=$2,payment_url=$3,
     provider_status='observed_unverified',last_checked_at=$4,invoice_expires_at=LEAST(invoice_expires_at,$5::timestamptz)
     WHERE id=$1`, a.ID, transaction, payURL, j.drafts.now(), expiry)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE orders SET status='unknown',allowed_actions=ARRAY['view','resolve'] WHERE id=$1 AND status IN ('creating','unknown')`, a.OrderID)
		return err
	})
}
func (j *AttemptJournal) checkApplicability(ctx context.Context, c AttemptCommand, creating bool) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error { return j.applicabilityLocked(ctx, tx, c, a, creating) })
}
func (j *AttemptJournal) applicabilityLocked(ctx context.Context, tx *sql.Tx, c AttemptCommand, a AttemptRecord, creating bool) error {
	if creating {
		q, err := orderdraft.Restore(a.Prepared.UnverifiedServerContext().Snapshot, a.SnapshotHash)
		if err != nil {
			return err
		}
		if err = quoteSaleSafety(ctx, tx, c.OwnerID, q, j.drafts.now()); err != nil {
			return err
		}
		if err = promoClaimAllowed(ctx, tx, c.OrderID, c.OwnerID, q); err != nil {
			return err
		}
	}
	if creating && a.State != "creating" {
		return ErrAttemptResolution
	}
	var revision int64
	var state, orderStatus string
	var discounted bool
	var until time.Time
	if err := tx.QueryRowContext(ctx, `SELECT u.revision,u.access_state,o.valid_until,o.status,o.snapshot ? 'discount' FROM users u JOIN orders o ON o.user_id=u.id WHERE o.id=$1 AND u.id=$2`, c.OrderID, c.OwnerID).Scan(&revision, &state, &until, &orderStatus, &discounted); err != nil {
		return err
	}
	if !creating {
		if a.SupersededAt.Valid {
			return orderdraft.ErrExpired
		}
		until = invoiceDeadline(until, a.InvoiceExpiresAt.Time, a.Prepared.UnverifiedServerContext().PaymentMethod != 0 && !discounted)
	}
	if orderStatus != "creating" && orderStatus != "unknown" && orderStatus != "pending" {
		return ErrAttemptResolution
	}
	if state != "enabled" {
		return orderdraft.ErrUnavailable
	}
	if revision != a.Prepared.UnverifiedServerContext().AccountRevision {
		return orderdraft.ErrAccountChanged
	}
	if !j.drafts.now().Before(until) {
		return orderdraft.ErrExpired
	}
	return nil
}

// Only the synchronous coordinator calls this after a Fresh Claim AND after
// Guard returned without entering its create callback. No provider transport
// exists before that callback; cancellation-ignoring transport is therefore
// NOT mistaken for no-send. Never used to clear an ambiguous sent request.
func (j *AttemptJournal) abortUnsent(ctx context.Context, c AttemptCommand) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if a.State != "creating" || a.ExternalTx != "" {
			return ErrAttemptResolution
		}
		var paid bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events WHERE order_id=$1 AND kind='paid')`, a.OrderID).Scan(&paid); err != nil {
			return err
		}
		if paid {
			return ErrAttemptResolution
		}
		_, err := tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',provider_status='local_no_send',last_evidence='{"origin":"local_synchronous_guard_before_callback","no_transport_entered":true}',last_checked_at=$2 WHERE id=$1`, a.ID, j.drafts.now())
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE orders SET status='draft',allowed_actions=ARRAY['pay','view'] WHERE id=$1 AND status='creating'`, a.OrderID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrAttemptResolution
		}
		return nil
	})
}

// ResolveTestInvoiceNoSend handles only the private, one-ruble TEST path. It
// requires a fresh signed-payload export observation AND the durable dispatch
// audit to be absent. ConsumeTestInvoice commits that audit before Platega
// transport; therefore its absence proves this attempt could not be sent.
// Export absence by itself is never accepted as no-charge/no-send proof.
func (j *AttemptJournal) ResolveTestInvoiceNoSend(ctx context.Context, c AttemptCommand, providerProof payment.TestInvoiceExportNoMatch) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		ctxExact := exactAttemptContext(a)
		if a.Provider != "platega" || ctxExact.AmountMinor != 100 || ctxExact.Currency != "RUB" || !providerProof.Matches(ctxExact) {
			return ErrAttemptScope
		}
		if (a.State != "unknown" || a.ProviderStatus != "ambiguous" || a.ExternalTx != "") && !(a.State == "terminal" && a.ProviderStatus == "local_no_send" && a.ExternalTx == "") {
			return ErrAttemptResolution
		}
		var dispatch, paid bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE action='test_invoice_dispatch' AND safe_diff::jsonb->>'attempt_id'=$1), EXISTS(SELECT 1 FROM financial_events WHERE order_id=$2 AND kind='paid')`, a.ID, a.OrderID).Scan(&dispatch, &paid); err != nil {
			return err
		}
		if dispatch || paid {
			return ErrAttemptResolution
		}
		from, to, rows := providerProof.Window()
		lastEvidence, err := json.Marshal(struct {
			Origin              string    `json:"origin"`
			DispatchAuditAbsent bool      `json:"dispatch_audit_absent"`
			SignedExportNoMatch bool      `json:"signed_export_no_match"`
			ExportFrom          time.Time `json:"export_from"`
			ExportTo            time.Time `json:"export_to"`
			ExportRows          int       `json:"export_rows"`
		}{"test_invoice_fenced_no_send", true, true, from, to, rows})
		if err != nil {
			return err
		}
		if a.State == "terminal" {
			return nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET state='terminal',provider_status='local_no_send',last_evidence=$2,last_checked_at=$3 WHERE id=$1 AND state='unknown' AND provider_status='ambiguous' AND external_tx IS NULL`, a.ID, string(lastEvidence), j.drafts.now())
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE orders SET status='draft',allowed_actions=ARRAY['pay','view'] WHERE id=$1 AND status='unknown'`, a.OrderID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count != 1 {
			return ErrAttemptResolution
		}
		return nil
	})
}
