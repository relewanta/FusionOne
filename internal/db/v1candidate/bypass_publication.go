package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

type BypassPublicationCommand struct {
	ID, PackageID, Reason string
	ExpectedRevision      int64
}

// PublishBypass requires the same current owner, verified provider limits and
// fresh stock-Panel separation evidence as paid order admission.
func (p *CatalogPublisher) PublishBypass(ctx context.Context, c BypassPublicationCommand) error {
	if p == nil || !validCatalogID(c.ID) || !validCatalogID(c.PackageID) || !safeEvidenceRef.MatchString(c.Reason) || c.ExpectedRevision < 1 {
		return ErrPaidPublication
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	safety, err := p.safety(ctx, tx)
	if err != nil {
		return err
	}
	var prior []byte
	var by, reason, action string
	err = tx.QueryRowContext(ctx, `SELECT actor,reason,action,safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&by, &reason, &action, &prior)
	if err == nil {
		var saved BypassPublicationCommand
		if by != actor.FromContext(ctx).ID || reason != c.Reason || action != "bypass_published" || json.Unmarshal(prior, &saved) != nil || saved != c {
			return ErrResolutionConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var b orderdraft.BypassPackage
	var state string
	var groups []byte
	var bypassEnabled bool
	if err = tx.QueryRowContext(ctx, `SELECT enabled FROM bypass_admin_config WHERE singleton FOR SHARE`).Scan(&bypassEnabled); err != nil || !bypassEnabled {
		return ErrPaidPublication
	}
	err = tx.QueryRowContext(ctx, `SELECT id::text,revision,bytes,price_minor,currency,rounding_policy,psp_minimum_minor,squad_uuids,sale_state FROM bypass_packages WHERE id=$1 FOR UPDATE`, c.PackageID).Scan(&b.ID, &b.Revision, &b.Bytes, &b.PriceMinor, &b.Currency, &b.Rounding, &b.PSPMinimumMinor, &groups, &state)
	if err != nil {
		return err
	}
	if b.Revision != c.ExpectedRevision || state == "retired" || b.PSPMinimumMinor < safety.MinimumMinor {
		return ErrPaidPublication
	}
	if err = json.Unmarshal(groups, &b.SquadUUIDs); err != nil {
		return ErrPaidPublication
	}
	quote, err := orderdraft.BypassFromServer(b, safety.Limits)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(b.SquadUUIDs))
	for _, value := range quote.Snapshot().Bypass.SquadUUIDs {
		ids = append(ids, uuid.MustParse(value))
	}
	var matches bool
	if err = tx.QueryRowContext(ctx, `SELECT bypass_hash=$1 FROM inbound_guard_state WHERE singleton`, decreaseHash(ids)).Scan(&matches); err != nil || !matches {
		return ErrInboundUnsafe
	}
	var policy catalog.ServerPolicy
	var rawPolicy []byte
	if err = tx.QueryRowContext(ctx, `SELECT id::text,revision,included_devices,ordinary_policy FROM product_policy WHERE singleton`).Scan(&policy.ID, &policy.Revision, &policy.IncludedDevices, &rawPolicy); err != nil {
		return err
	}
	var input struct {
		Squads []string `json:"squad_uuids"`
	}
	if err = strictCatalogJSON(rawPolicy, &input); err != nil {
		return err
	}
	policy.SquadUUIDs = input.Squads
	valid, err := catalog.NewPolicy(policy)
	if err != nil {
		return err
	}
	if err = requireSafePolicy(ctx, tx, valid.Hash(), p.now().UTC()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE bypass_packages SET sale_state='available',revision=revision+1 WHERE id=$1`, c.PackageID); err != nil {
		return err
	}
	if err = refundAudit(ctx, tx, c.ID, actor.FromContext(ctx).ID, c.Reason, "bypass_published", c, p.now()); err != nil {
		return err
	}
	return tx.Commit()
}
