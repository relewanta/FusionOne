package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/recovery"
)

// DraftPolicy is explicit server configuration. There is no default quote TTL,
// PSP maximum or native admission limit. Runtime capabilities remain unproven.
type DraftPolicy struct {
	TTL           time.Duration
	Limits        orderdraft.Limits
	DataPolicyRef string
}
type DraftStore struct {
	requireConsent bool
	db             *sql.DB
	policy         DraftPolicy
	now            func() time.Time
	promos         *PromoStore
}

func NewDraftStore(ctx context.Context, db *sql.DB, policy DraftPolicy, now func() time.Time) (*DraftStore, error) {
	if policy.DataPolicyRef == "" {
		return nil, orderdraft.ErrInvalid
	}
	return newDraftStore(ctx, db, policy, now)
}

func newDraftStore(ctx context.Context, db *sql.DB, policy DraftPolicy, now func() time.Time) (*DraftStore, error) {
	if now == nil || policy.TTL <= 0 || policy.TTL%time.Microsecond != 0 {
		return nil, orderdraft.ErrInvalid
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return nil, err
	}
	return &DraftStore{db: db, policy: policy, now: now}, nil
}

// Command comes from an authenticated server boundary; ID is issued by server.
// Selecting different terms needs a NEW ID. Read is the explicit resume path.
// The hash is a selection precondition, NEVER a client-supplied price/policy.
type DraftCommand struct {
	ID, OwnerID, OfferID, SelectedTermsHash, Channel, GrantRef string
	Devices                                                    int64
	ExpectedAccountRevision                                    int64
	PaymentMethod                                              int
	ExpectedAmount                                             int64
}
type Draft struct {
	ID, OwnerID, Channel, Status string
	Quote                        orderdraft.Quote
	AccountRevision              int64
	PaymentMethod                int
	CreatedAt, ValidUntil        time.Time
}

const draftSelect = `SELECT id,user_id,channel,status,snapshot,snapshot_hash,account_revision,created_at,valid_until,kind,schema_version,amount_minor,currency,payment_method FROM orders`

func readDraft(row catalogScanner) (Draft, error) {
	var d Draft
	var raw []byte
	var digest, kind, currency string
	var version int
	var amount int64
	err := row.Scan(&d.ID, &d.OwnerID, &d.Channel, &d.Status, &raw, &digest, &d.AccountRevision, &d.CreatedAt, &d.ValidUntil, &kind, &version, &amount, &currency, &d.PaymentMethod)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return Draft{}, err
	}
	d.Quote, err = orderdraft.Restore(raw, digest)
	if err != nil {
		return Draft{}, err
	}
	s := d.Quote.Snapshot()
	if version != 1 || kind != s.Kind || amount != s.AmountMinor || currency != s.Currency || d.AccountRevision <= 0 || !d.ValidUntil.After(d.CreatedAt) {
		return Draft{}, orderdraft.ErrInvalid
	}
	if s.Addon != nil && (s.Addon.OwnerID != d.OwnerID || !s.Addon.QuotedAt.Equal(d.CreatedAt) || !s.Addon.ValidUntil.Equal(d.ValidUntil)) {
		return Draft{}, orderdraft.ErrInvalid
	}
	d.CreatedAt = d.CreatedAt.UTC()
	d.ValidUntil = d.ValidUntil.UTC()
	return d, nil
}
func (s *DraftStore) Read(ctx context.Context, id, owner string) (Draft, error) {
	if !validCatalogID(id) || !validCatalogID(owner) {
		return Draft{}, orderdraft.ErrInvalid
	}
	return readDraft(s.db.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, id, owner))
}
func validChannel(v string) bool {
	return v == "web" || v == "miniapp" || v == "telegram" || v == "operator"
}
func (s *DraftStore) CreateOrdinary(ctx context.Context, c DraftCommand) (Draft, error) {
	if s.policy.DataPolicyRef == "" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || !validCatalogID(c.OfferID) || !validChannel(c.Channel) || len(c.SelectedTermsHash) != 64 {
		return Draft{}, orderdraft.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	if err = inboundSaleLock(ctx, tx); err != nil {
		return Draft{}, err
	}
	if _, err = s.consentVersion(ctx, tx, c.OwnerID); err != nil {
		return Draft{}, err
	}
	var revision int64
	var state string
	err = tx.QueryRowContext(ctx, `SELECT revision,access_state FROM users WHERE id=$1 FOR UPDATE`, c.OwnerID).Scan(&revision, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return Draft{}, err
	}
	old, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err == nil {
		snap := old.Quote.Snapshot()
		if old.PaymentMethod != c.PaymentMethod || (c.PaymentMethod != 0 && (c.ExpectedAmount != snap.AmountMinor || c.ExpectedAccountRevision != old.AccountRevision)) || discountGrantRef(snap.Discount) != c.GrantRef || snap.Terms.OfferID != c.OfferID || snap.TermsHash != c.SelectedTermsHash || snap.Devices != c.Devices || old.Channel != c.Channel {
			return Draft{}, orderdraft.ErrSelectionChanged
		}
		return old, nil // Own explicit replay preserves terms even if catalog changes.
	}
	if !errors.Is(err, orderdraft.ErrUnavailable) {
		return Draft{}, err
	}
	if c.PaymentMethod == 0 {
		// A second device can submit a fresh draft ID while the first device's
		// invoice is still unresolved. Reuse that immutable order when the selected
		// purchase is identical; otherwise keep the account fenced until the first
		// invoice is resolved. The account row lock above serializes this decision
		// with payment-attempt creation.
		active, activeErr := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=(SELECT order_id FROM payment_attempts WHERE user_id=$1 AND state IN ('creating','unknown','pending') AND superseded_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 1) AND user_id=$1`, c.OwnerID))
		if activeErr == nil {
			activeSnapshot := active.Quote.Snapshot()
			if activeSnapshot.Kind != "ordinary_period" || activeSnapshot.Terms.OfferID != c.OfferID || activeSnapshot.TermsHash != c.SelectedTermsHash || activeSnapshot.Devices != c.Devices || discountGrantRef(activeSnapshot.Discount) != c.GrantRef {
				return Draft{}, ErrActivePurchase
			}
			return active, nil
		}
		if !errors.Is(activeErr, orderdraft.ErrUnavailable) {
			return Draft{}, activeErr
		}
	}
	if c.ExpectedAccountRevision > 0 && revision != c.ExpectedAccountRevision {
		return Draft{}, orderdraft.ErrAccountChanged
	}
	// Avoid exposing another owner's order through a unique-key/database error.
	var occupied bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=$1)`, c.ID).Scan(&occupied)
	if err != nil {
		return Draft{}, err
	}
	if occupied || state != "enabled" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	offer, err := readCatalogOffer(tx.QueryRowContext(ctx, catalogSelect+` WHERE t.id=$1`, c.OfferID))
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return Draft{}, err
	}
	terms, err := offer.Select()
	if err != nil {
		return Draft{}, err
	}
	if terms.Hash() != c.SelectedTermsHash {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	if err = requireSafePolicy(ctx, tx, terms.Snapshot().PolicyHash, s.now()); err != nil {
		return Draft{}, err
	}
	if c.PaymentMethod == 0 {
		// Identical still-valid drafts are the same purchase intent. Reuse the
		// immutable order before reserving promo capacity or issuing a second order
		// ID; this makes two-device selection requests converge under the account
		// row lock above.
		rows, err := tx.QueryContext(ctx, draftSelect+` WHERE user_id=$1 AND status='draft' AND kind='ordinary_period' AND payment_method=0 AND valid_until>$2 ORDER BY created_at DESC,id DESC`, c.OwnerID, s.now().UTC())
		if err != nil {
			return Draft{}, err
		}
		for rows.Next() {
			candidate, readErr := readDraft(rows)
			if readErr != nil {
				rows.Close()
				return Draft{}, readErr
			}
			candidateSnapshot := candidate.Quote.Snapshot()
			if candidate.Channel == c.Channel && candidate.AccountRevision == revision && candidateSnapshot.TermsHash == c.SelectedTermsHash && candidateSnapshot.Devices == c.Devices && discountGrantRef(candidateSnapshot.Discount) == c.GrantRef {
				if err = rows.Close(); err != nil {
					return Draft{}, err
				}
				if err = tx.Commit(); err != nil {
					return Draft{}, err
				}
				return candidate, nil
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return Draft{}, err
		}
		if err = rows.Close(); err != nil {
			return Draft{}, err
		}
	}
	quote, err := orderdraft.Ordinary(terms, c.Devices, s.policy.Limits)
	if c.GrantRef != "" {
		if s.promos == nil {
			return Draft{}, ErrPromoGrant
		}
		quote, err = s.promos.discountQuote(ctx, tx, c, terms)
	}
	if err != nil {
		return Draft{}, err
	}
	snap := quote.Snapshot()
	if c.PaymentMethod != 0 && snap.AmountMinor != c.ExpectedAmount {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	created := s.now().UTC().Truncate(time.Microsecond)
	if c.PaymentMethod != 0 {
		err = tx.QueryRowContext(ctx, `SELECT GREATEST($2::timestamptz,MAX(created_at)+interval '1 microsecond') FROM orders WHERE user_id=$1`, c.OwnerID, created).Scan(&created)
		if err != nil {
			return Draft{}, err
		}
		created = created.UTC()
	}
	until := created.Add(s.policy.TTL)
	if c.GrantRef != "" {
		until, err = s.promos.discountExpiry(ctx, tx, c.GrantRef, until)
		if err != nil {
			return Draft{}, err
		}
	}
	if created.IsZero() || !until.After(created) {
		return Draft{}, orderdraft.ErrInvalid
	}
	// Advisory current/future configuration admission under this same account
	// lock. It reserves no right; verified payment rechecks in the allocator.
	stored, err := loadPeriods(ctx, tx, c.OwnerID)
	if err != nil {
		return Draft{}, err
	}
	ledger, err := allocationLedger(ctx, tx, c.OwnerID, created, stored)
	if err != nil {
		return Draft{}, err
	}
	billing, err := terms.BillingTerms()
	if err != nil {
		return Draft{}, err
	}
	if err = ledger.CheckPaidConfiguration(billing, c.Devices); err != nil {
		return Draft{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at,payment_method) VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,$10,'draft',ARRAY['pay','view'],$11,$12) ON CONFLICT(id) DO NOTHING`, c.ID, c.OwnerID, snap.Kind, string(quote.Bytes()), quote.Hash(), snap.AmountMinor, snap.Currency, until, revision, c.Channel, created, c.PaymentMethod)
	if err != nil {
		return Draft{}, err
	}
	result, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err != nil {
		return Draft{}, err
	}
	if c.GrantRef != "" {
		if err = s.promos.reserve(ctx, tx, result, c.GrantRef); err != nil {
			return Draft{}, err
		}
	}
	if result.Quote.Hash() != quote.Hash() {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	if err = tx.Commit(); err != nil {
		return Draft{}, err
	}
	return result, nil
}

// PreparedForNewAttempt reads owner/order/VERIFIED bindings in one snapshot.
// It does not create an attempt or authorize a later charge: T022 must recheck
// account/order state under SQL locks when durably claiming the attempt.
func (s *DraftStore) PreparedForNewAttempt(ctx context.Context, id, owner string) (recovery.Prepared, error) {
	if !validCatalogID(id) || !validCatalogID(owner) {
		return recovery.Prepared{}, orderdraft.ErrInvalid
	}
	// Repeatable-read keeps Read and verified mapping at one DB snapshot without
	// requiring a catalog read, even after an offer is retired/deleted.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return recovery.Prepared{}, err
	}
	defer tx.Rollback()
	d, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, id, owner))
	if err != nil {
		return recovery.Prepared{}, err
	}
	var mapping recovery.Mapping
	var email sql.NullString
	var telegram sql.NullInt64
	var revision int64
	var state string
	err = tx.QueryRowContext(ctx, `SELECT id,verified_email,telegram_id,revision,access_state FROM users WHERE id=$1`, owner).Scan(&mapping.UserID, &email, &telegram, &revision, &state)
	if err != nil {
		return recovery.Prepared{}, err
	}
	mapping.VerifiedEmail = email.String
	mapping.TelegramID = telegram.Int64
	if state != "enabled" || d.Status != "draft" {
		return recovery.Prepared{}, orderdraft.ErrUnavailable
	}
	if revision != d.AccountRevision {
		return recovery.Prepared{}, orderdraft.ErrAccountChanged
	}
	if !s.now().Before(d.ValidUntil) {
		return recovery.Prepared{}, orderdraft.ErrExpired
	}
	snap := d.Quote.Snapshot()
	if err = quoteSaleSafety(ctx, tx, owner, d.Quote, s.now()); err != nil {
		return recovery.Prepared{}, err
	}
	return recovery.NewPreparedFromServer(owner, recovery.ServerContext{Version: 1, OrderID: d.ID, OwnerID: d.OwnerID, Kind: snap.Kind, AccountRevision: d.AccountRevision, PaymentMethod: d.PaymentMethod, Quantity: snap.Units, AmountMinor: snap.AmountMinor, Currency: snap.Currency, SnapshotVersion: 1, SnapshotHash: d.Quote.Hash(), Snapshot: d.Quote.Bytes(), Mapping: mapping, CreatedAt: d.CreatedAt, ValidUntil: d.ValidUntil, DataPolicyRef: s.policy.DataPolicyRef}, orderdraft.VerifyRecoverySnapshot)
}
