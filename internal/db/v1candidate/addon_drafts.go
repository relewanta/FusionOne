package v1candidate

import (
	"context"
	"errors"
	"time"

	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

// Only selection/preconditions from an authenticated owner boundary. There is
// no client amount/rate/rounding/end; ID comes from the server.
type AddonDraftCommand struct {
	ID, OwnerID, PeriodID, Channel                                             string
	Quantity, ExpectedPeriodRevision, ExpectedAnchorVersion, ExpectedBaseLimit int64
	ExpectedAccountRevision                                                    int64
}

func (s *DraftStore) CreateAddon(ctx context.Context, c AddonDraftCommand) (Draft, error) {
	if s.policy.DataPolicyRef == "" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || !validCatalogID(c.PeriodID) || !validChannel(c.Channel) || c.Quantity <= 0 || c.ExpectedPeriodRevision <= 0 || c.ExpectedAnchorVersion <= 0 || c.ExpectedBaseLimit < 3 {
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
	if err = tx.QueryRowContext(ctx, `SELECT revision,access_state FROM users WHERE id=$1 FOR UPDATE`, c.OwnerID).Scan(&revision, &state); err != nil {
		return Draft{}, err
	}
	old, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err == nil {
		q := old.Quote.Snapshot()
		b := q.Addon
		if q.Kind != "device_extension" || b == nil || q.Units != c.Quantity || b.PeriodID != c.PeriodID || b.PeriodRevision != c.ExpectedPeriodRevision || b.AnchorVersion != c.ExpectedAnchorVersion || b.BaseLimit != c.ExpectedBaseLimit || old.Channel != c.Channel {
			return Draft{}, orderdraft.ErrSelectionChanged
		}
		return old, nil
	}
	if !errors.Is(err, orderdraft.ErrUnavailable) {
		return Draft{}, err
	}
	if c.ExpectedAccountRevision > 0 && revision != c.ExpectedAccountRevision {
		return Draft{}, orderdraft.ErrAccountChanged
	}
	if state != "enabled" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	var occupied bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=$1)`, c.ID).Scan(&occupied); err != nil {
		return Draft{}, err
	}
	if occupied {
		return Draft{}, orderdraft.ErrUnavailable
	}
	created := s.now().Round(0).UTC().Truncate(time.Microsecond)
	stored, err := loadPeriods(ctx, tx, c.OwnerID)
	if err != nil {
		return Draft{}, err
	}
	var current *PeriodTerms
	for _, p := range stored {
		if p.ID == c.PeriodID && p.State != "cancelled" && !created.Before(p.Period.Start) && created.Before(p.Period.End) {
			v := p
			current = &v
		}
	}
	// Do not freeze provisional first-activation dates. Real native authority is
	// still required before the source can be claimed applied in production.
	if current == nil || current.Quote == nil || current.Period.Source.Kind != "paid" || current.AnchorVersion != current.AppliedAnchorVersion {
		return Draft{}, orderdraft.ErrUnavailable
	}
	ledger, err := allocationLedger(ctx, tx, c.OwnerID, created, stored)
	if err != nil {
		return Draft{}, err
	}
	base := ledger.CapAt(created)
	if current.PeriodRevision != c.ExpectedPeriodRevision || current.AnchorVersion != c.ExpectedAnchorVersion || base != c.ExpectedBaseLimit {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	snapshot := current.Quote.Snapshot()
	terms, err := catalog.RestoreOwned(snapshot.Terms, snapshot.TermsHash)
	if err != nil {
		return Draft{}, err
	}
	if err = requireSafePolicy(ctx, tx, current.Policy.Hash(), created); err != nil {
		return Draft{}, err
	}
	until := created.Add(s.policy.TTL)
	if until.After(current.Period.End) {
		until = current.Period.End
	}
	basis := orderdraft.AddonBasis{OwnerID: c.OwnerID, PeriodID: current.ID, SourceOrderID: current.Period.Source.OrderID, PeriodRevision: current.PeriodRevision, AnchorVersion: current.AnchorVersion, BaseLimit: base, PeriodStart: current.Period.Start, PeriodEnd: current.Period.End, QuotedAt: created, ValidUntil: until}
	quote, err := orderdraft.DeviceExtension(terms, c.Quantity, basis, s.policy.Limits)
	if err != nil {
		return Draft{}, err
	}
	q := quote.Snapshot()
	_, err = tx.ExecContext(ctx, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at) VALUES($1,$2,$3,1,$4,$5,$6,$7,$8,$9,$10,'draft',ARRAY['pay','view'],$11) ON CONFLICT(id) DO NOTHING`, c.ID, c.OwnerID, q.Kind, string(quote.Bytes()), quote.Hash(), q.AmountMinor, q.Currency, until, revision, c.Channel, created)
	if err != nil {
		return Draft{}, err
	}
	result, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err != nil {
		return Draft{}, err
	}
	if result.Quote.Hash() != quote.Hash() {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	return result, tx.Commit()
}
