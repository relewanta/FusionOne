package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/google/uuid"
	"strconv"
)

// CreateOwnerMailing commits creation and safe audit together. Queue publication
// remains after commit; retries reuse the original request key and task ID.
func (r *Repository) CreateOwnerMailing(ctx context.Context, key uuid.UUID, text, buttons string) (*AdminMailing, error) {
	var record *AdminMailing
	err := r.WithTx(ctx, func(tx *Repository) error {
		// Serialize retries including authorization after a wait; the key is not a
		// credential and never enters the audit body.
		if _, err := tx.db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:mailing:'||$1,0))`, key.String()); err != nil {
			return err
		}
		var created bool
		var err error
		record, created, err = tx.createAdminMailing(ctx, key, text, buttons)
		if err != nil {
			return err
		}
		if !created {
			return tx.authorizeOwnerWrite(ctx)
		}
		raw, _ := json.Marshal([2]string{record.Text, record.Buttons})
		digest := sha256.Sum256(raw)
		revision, err := tx.OwnerRecordRevision(ctx, "mailing", strconv.Itoa(record.ID), hex.EncodeToString(digest[:]))
		if err != nil {
			return err
		}
		return tx.WriteOwnerAudit(ctx, OwnerAudit{Resource: "mailing", SubjectID: strconv.Itoa(record.ID), Action: "create", AfterRevision: revision, ChangedFields: []string{"text", "buttons"}})
	})
	if err != nil {
		return nil, err
	}
	return record, nil
}
