package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

type BypassDraftCommand struct {
	ID, OwnerID, PackageID, SelectionHash, Channel string
	ExpectedAccountRevision                        int64
}

func (s *DraftStore) BypassQuote(ctx context.Context, id string) (orderdraft.Quote, error) {
	if !validCatalogID(id) {
		return orderdraft.Quote{}, orderdraft.ErrInvalid
	}
	return s.readBypassQuote(ctx, s.db, id)
}

type bypassQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *DraftStore) readBypassQuote(ctx context.Context, db bypassQuery, id string) (orderdraft.Quote, error) {
	var p orderdraft.BypassPackage
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT id,revision,bytes,price_minor,currency,rounding_policy,psp_minimum_minor,squad_uuids
	 FROM bypass_packages WHERE id=$1 AND sale_state='available'
	 AND EXISTS(SELECT 1 FROM bypass_admin_config WHERE singleton AND enabled)`, id).Scan(&p.ID, &p.Revision, &p.Bytes, &p.PriceMinor, &p.Currency, &p.Rounding, &p.PSPMinimumMinor, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return orderdraft.Quote{}, orderdraft.ErrUnavailable
	}
	if err != nil {
		return orderdraft.Quote{}, err
	}
	if err = json.Unmarshal(raw, &p.SquadUUIDs); err != nil {
		return orderdraft.Quote{}, orderdraft.ErrInvalid
	}
	return orderdraft.BypassFromServer(p, s.policy.Limits)
}

// quoteSaleSafety checks the actual frozen kind. GB credits do not require an
// active ordinary subscription to be purchased; USE remains separately gated.
// The buyer's affected current routing policy (or current common policy when
// absent) and the server-bound bypass config must still be safe for a new sale.
func quoteSaleSafety(ctx context.Context, tx *sql.Tx, owner string, q orderdraft.Quote, now time.Time) error {
	v := q.Snapshot()
	if v.Kind != "bypass_pack" {
		return requireSafePolicy(ctx, tx, v.Terms.PolicyHash, now)
	}
	if v.Bypass == nil {
		return orderdraft.ErrInvalid
	}
	ids := make([]uuid.UUID, len(v.Bypass.SquadUUIDs))
	for i, s := range v.Bypass.SquadUUIDs {
		ids[i] = uuid.MustParse(s)
	}
	var matches bool
	if err := tx.QueryRowContext(ctx, `SELECT bypass_hash=$1 FROM inbound_guard_state WHERE singleton`, decreaseHash(ids)).Scan(&matches); err != nil || !matches {
		return ErrInboundUnsafe
	}
	periods, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return err
	}
	for _, p := range periods {
		if p.State != "cancelled" && !now.Before(p.Period.Start) && now.Before(p.Period.End) {
			return requireSafePolicy(ctx, tx, p.Policy.Hash(), now)
		}
	}
	var p catalog.ServerPolicy
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT id,revision,included_devices,ordinary_policy FROM product_policy WHERE singleton`).Scan(&p.ID, &p.Revision, &p.IncludedDevices, &raw); err != nil {
		return ErrInboundUnsafe
	}
	var groups struct {
		Squads []string `json:"squad_uuids"`
	}
	if strictCatalogJSON(raw, &groups) != nil {
		return ErrInboundUnsafe
	}
	p.SquadUUIDs = groups.Squads
	policy, err := catalog.NewPolicy(p)
	if err != nil {
		return err
	}
	return requireSafePolicy(ctx, tx, policy.Hash(), now)
}

func (s *DraftStore) CreateBypass(ctx context.Context, c BypassDraftCommand) (Draft, error) {
	if s.policy.DataPolicyRef == "" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	if !validCatalogID(c.ID) || !validCatalogID(c.OwnerID) || !validCatalogID(c.PackageID) || len(c.SelectionHash) != 64 || !validChannel(c.Channel) {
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
		v := old.Quote.Snapshot()
		if v.Bypass == nil || v.Bypass.ID != c.PackageID || old.Quote.Hash() != c.SelectionHash || old.Channel != c.Channel {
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
	var occupied bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE id=$1)`, c.ID).Scan(&occupied); err != nil {
		return Draft{}, err
	}
	if occupied || state != "enabled" {
		return Draft{}, orderdraft.ErrUnavailable
	}
	quote, err := s.readBypassQuote(ctx, tx, c.PackageID)
	if err != nil {
		return Draft{}, err
	}
	if quote.Hash() != c.SelectionHash {
		return Draft{}, orderdraft.ErrSelectionChanged
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	if err = quoteSaleSafety(ctx, tx, c.OwnerID, quote, now); err != nil {
		return Draft{}, err
	}
	v := quote.Snapshot()
	_, err = tx.ExecContext(ctx, `INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,allowed_actions,created_at) VALUES($1,$2,'bypass_pack',1,$3,$4,$5,'RUB',$6,$7,$8,'draft',ARRAY['pay','view'],$9)`, c.ID, c.OwnerID, string(quote.Bytes()), quote.Hash(), v.AmountMinor, now.Add(s.policy.TTL), revision, c.Channel, now)
	if err != nil {
		return Draft{}, err
	}
	out, err := readDraft(tx.QueryRowContext(ctx, draftSelect+` WHERE id=$1 AND user_id=$2`, c.ID, c.OwnerID))
	if err != nil {
		return Draft{}, err
	}
	return out, tx.Commit()
}
