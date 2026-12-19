package r1profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
)

type canonicalRefundBenefitAuthority struct{}

func (canonicalRefundBenefitAuthority) AuthorizeRefundBenefit(ctx context.Context, tx *sql.Tx, p actor.Principal, revision int64, c v1candidate.RefundBenefitCommand, now time.Time) error {
	if err := (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, now); err != nil {
		return err
	}
	// ResolutionRef is created by OwnerOperations from its durable command ID;
	// neither free-form evidence nor a money-to-bytes conversion grants rights.
	var raw []byte
	var who, reason string
	if err := tx.QueryRowContext(ctx, `SELECT safe_diff,actor,reason FROM admin_audit WHERE id=$1 AND action='owner_operation_requested'`, c.ResolutionRef).Scan(&raw, &who, &reason); err != nil {
		return actor.ErrForbidden
	}
	var command v1candidate.OwnerOperationCommand
	if json.Unmarshal(raw, &command) != nil || who != p.ID || reason != c.Reason || command.ID != c.ResolutionRef || command.Action != "refund_compensate" || command.OwnerID != c.OwnerID || command.OrderID != c.OrderID || command.RefundEventID != c.RefundEventID || command.UnusedBytes != c.UnusedBytes || command.Revision != revision || command.Reason != c.Reason {
		return actor.ErrForbidden
	}
	return nil
}
