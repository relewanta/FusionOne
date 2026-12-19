package backupmedia

import (
	"context"
	"database/sql"
	"errors"
	"remnawave-fusion/internal/mediaguard"
	"time"
)

// ExportedSnapshot is valid only until the callback of WithExportedSnapshot ends.
// TransactionStartedAtUTC is a conservative lower bound for snapshot age.
type ExportedSnapshot struct {
	ID                      string
	TransactionStartedAtUTC time.Time
}

// WithExportedSnapshot provides one readonly repeatable-read view to a manifest
// reader and native pg_dump --snapshot. It does not stop application writers.
// This is a DB-only primitive: callers still need object GC protection, config
// locking, encryption and publication receipts. It is not wired to the backup
// CLI or a scheduler and does not claim a complete online backup.
func WithExportedSnapshot(ctx context.Context, db *sql.DB, use func(context.Context, *sql.Tx, ExportedSnapshot) error) error {
	if ctx == nil || db == nil || use == nil {
		return errors.New("snapshot context, database and consumer are required")
	}
	return withExportedSnapshot(ctx, db, use)
}

// WithProtectedSnapshot blocks physical support/guide GC before establishing the
// DB view and until dump and referenced object copying have both completed.
// The consumer must use tx for SQL: no extra pool slot is needed by this API.
// A bounded context is mandatory. This alone is not a published online backup.
func WithProtectedSnapshot(ctx context.Context, db *sql.DB, use func(context.Context, *sql.Tx, ExportedSnapshot) error) error {
	if use == nil {
		return errors.New("snapshot consumer is required")
	}
	return mediaguard.WithConnection(ctx, db, true, func(ctx context.Context, conn *sql.Conn) error {
		return withExportedSnapshot(ctx, conn, use)
	})
}

type snapshotBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func withExportedSnapshot(ctx context.Context, db snapshotBeginner, use func(context.Context, *sql.Tx, ExportedSnapshot) error) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var snapshot ExportedSnapshot
	if err = tx.QueryRowContext(ctx, `SELECT pg_export_snapshot(), transaction_timestamp()`).Scan(&snapshot.ID, &snapshot.TransactionStartedAtUTC); err != nil {
		return err
	}
	if snapshot.ID == "" {
		return errors.New("database returned an empty snapshot identifier")
	}
	snapshot.TransactionStartedAtUTC = snapshot.TransactionStartedAtUTC.UTC()
	if err = use(ctx, tx, snapshot); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
