package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
)

// UpgradeStaffSecurityTEST is explicit, additive and restricted to a held TEST
// primary with the EXACT original source/catalog. Startup never runs DDL. It
// preserves all data, recovery epoch/hold/revision and immutable journal facts.
// Production/legacy upgrade is not authorized by this preparation.
func UpgradeStaffSecurityTEST(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7008001)`); err != nil {
		return err
	}
	var name string
	var held, unfinished bool
	if err = tx.QueryRowContext(ctx, `SELECT current_database(),recovery_hold,restore_completed_at IS NULL FROM security_recovery_state WHERE singleton FOR UPDATE`).Scan(&name, &held, &unfinished); err != nil {
		return err
	}
	if !strings.HasPrefix(name, "fusion_r1_test_") || !held || !unfinished {
		return errors.New("held_test_primary_required")
	}
	var source, stored string
	if err = tx.QueryRowContext(ctx, `SELECT source_hash,catalog_hash FROM schema_fingerprint WHERE singleton AND schema_version=1 FOR UPDATE`).Scan(&source, &stored); err != nil {
		return err
	}
	actual, err := catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if actual != stored {
		return errors.New("schema_catalog_drift")
	}
	if source == Fingerprint() {
		return tx.Commit()
	}
	old := sha256.Sum256([]byte(schemaSQL))
	if source != hex.EncodeToString(old[:]) {
		return errors.New("exact_original_schema_required")
	}
	if _, err = tx.ExecContext(ctx, staffSecuritySQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportTeamSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportTemplatesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, supportFilesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, subscriptionSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, paymentTimingSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, refundTimingSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, callbackStatusesSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, financeSettingsSQL); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, activationSourceSQL); err != nil {
		return err
	}
	if err = installGuideMedia(ctx, tx); err != nil {
		return err
	}
	actual, err = catalogHash(ctx, tx)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton AND schema_version=1`, Fingerprint(), actual); err != nil {
		return err
	}
	return tx.Commit()
}
