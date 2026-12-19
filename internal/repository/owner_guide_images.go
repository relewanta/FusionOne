package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
)

func guideImageRevision(asset *GuideImage) (string, error) {
	if asset.OwnerRevision <= 0 {
		return "", fmt.Errorf("guide revision unavailable")
	}
	raw, _ := json.Marshal([]any{asset.ID, asset.Mime, asset.Size, asset.OriginalSize, asset.Width, asset.Height, asset.DeleteRequestedAt.Valid, asset.PurgedAt.Valid})
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("v1:%d:%s", asset.OwnerRevision, hex.EncodeToString(digest[:])), nil
}
func (r *Repository) CreateOwnerGuideImage(ctx context.Context, asset *GuideImage) error {
	return r.createGuideImage(ctx, asset, true)
}
func (r *Repository) OwnerGuideReplay(ctx context.Context, id, hash string, admin int) (*GuideImage, error) {
	var asset *GuideImage
	err := r.WithTx(ctx, func(tx *Repository) error {
		var locked string
		if e := tx.db.QueryRowContext(ctx, `SELECT id FROM guide_images WHERE id=$1 FOR UPDATE`, id).Scan(&locked); e != nil {
			return e
		}
		var e error
		asset, e = tx.GetGuideImage(ctx, id)
		if e != nil {
			return e
		}
		if asset.RequestHash != hash || asset.CreatedBy != admin {
			return ErrOwnerOperationConflict
		}
		if asset.DeleteRequestedAt.Valid || asset.PurgedAt.Valid {
			return ErrGuideImageUnavailable
		}
		return tx.authorizeOwnerWrite(ctx)
	})
	return asset, err
}
func (r *Repository) RequestOwnerGuideImageDeletion(ctx context.Context, id, expected string) (*GuideImage, error) {
	var asset *GuideImage
	if expected == "" {
		return nil, ErrOwnerOperationConflict
	}
	err := r.WithTx(ctx, func(tx *Repository) error {
		if e := tx.LockAdminSettings(ctx); e != nil {
			return e
		}
		var locked string
		if e := tx.db.QueryRowContext(ctx, `SELECT id FROM guide_images WHERE id=$1 FOR UPDATE`, id).Scan(&locked); e != nil {
			return e
		}
		var e error
		asset, e = tx.GetGuideImage(ctx, id)
		if e != nil {
			return e
		}
		if asset.Revision != expected {
			return ErrOwnerOperationConflict
		}
		if asset.DeleteRequestedAt.Valid || asset.PurgedAt.Valid {
			return tx.authorizeOwnerWrite(ctx)
		}
		articles, e := tx.savedGuideArticles(ctx)
		if e != nil {
			return e
		}
		if len(GuideImageUses(articles, id)) > 0 {
			return ErrGuideImageInUse
		}
		operation := uuid.New()
		_, e = tx.db.ExecContext(ctx, `UPDATE guide_images SET delete_requested_at=NOW(),delete_operation_id=$2 WHERE id=$1`, id, operation)
		if e != nil {
			return e
		}
		asset, e = tx.GetGuideImage(ctx, id)
		if e != nil {
			return e
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "guide_image", SubjectID: id, Action: "update", BeforeRevision: expected, AfterRevision: asset.Revision, ChangedFields: []string{"delete_requested"}, OperationID: operation})
	})
	return asset, err
}
func (r *Repository) FinishOwnerGuideImageDeletion(ctx context.Context, id, expected string) error {
	return r.WithTx(ctx, func(tx *Repository) error {
		var locked string
		if e := tx.db.QueryRowContext(ctx, `SELECT id FROM guide_images WHERE id=$1 FOR UPDATE`, id).Scan(&locked); e != nil {
			return e
		}
		asset, e := tx.GetGuideImage(ctx, id)
		if e != nil {
			return e
		}
		if asset.Revision != expected {
			return ErrOwnerOperationConflict
		}
		if !asset.DeleteRequestedAt.Valid {
			return ErrGuideImageUnavailable
		}
		if asset.PurgedAt.Valid {
			return tx.authorizeOwnerWrite(ctx)
		}
		_, e = tx.db.ExecContext(ctx, `UPDATE guide_images SET purged_at=NOW() WHERE id=$1`, id)
		if e != nil {
			return e
		}
		after, e := tx.GetGuideImage(ctx, id)
		if e != nil {
			return e
		}
		// The purge confirmation is a distinct append-only audit event from the
		// initial delete request. Reusing DeleteOperationID violates the audit
		// table's unique operation_id constraint and leaves the image stuck in
		// delete_requested state after its file has already been removed.
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "guide_image", SubjectID: id, Action: "update", BeforeRevision: expected, AfterRevision: after.Revision, ChangedFields: []string{"purged"}, OperationID: uuid.New()})
	})
}
