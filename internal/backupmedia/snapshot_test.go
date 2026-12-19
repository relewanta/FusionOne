package backupmedia

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func snapshotDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	const dsn = "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3"
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("requires owned disposable PostgreSQL")
	}
	require.Equal(t, dsn, os.Getenv("INTEGRATION_DATABASE_URL"))
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := "snapshot_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(4)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = base.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		_ = base.Close()
	})
	_, err = db.Exec(`CREATE TABLE snapshot_rows(k text PRIMARY KEY,v bigint NOT NULL); INSERT INTO snapshot_rows VALUES('stable',1)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE files(storage_backend text,storage_key text,mime_type text,size bigint,support_state text);
CREATE TABLE guide_images(storage_backend text,storage_key text,mime_type text,size bigint,purged_at timestamptz);
INSERT INTO files VALUES('local','objects/old','application/octet-stream',3,'ready')`)
	require.NoError(t, err)
	return db, schema
}

func TestExportedSnapshotRequiresExplicitCapabilities(t *testing.T) {
	use := func(context.Context, *sql.Tx, ExportedSnapshot) error {
		t.Fatal("invalid consumer invoked")
		return nil
	}
	require.Error(t, WithExportedSnapshot(nil, nil, use))
	require.Error(t, WithExportedSnapshot(context.Background(), nil, use))
	require.Error(t, WithExportedSnapshot(context.Background(), new(sql.DB), nil))
}

func TestExportedSnapshotConcurrentWriterNativeDumpAndExpiry(t *testing.T) {
	db, schema := snapshotDB(t)
	require.Equal(t, "owned-disposable", os.Getenv("FUSION_P153_NATIVE_DUMP"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var token string
	err := WithExportedSnapshot(ctx, db, func(ctx context.Context, tx *sql.Tx, snapshot ExportedSnapshot) error {
		token = snapshot.ID
		require.False(t, snapshot.TransactionStartedAtUTC.IsZero())
		var readonly, isolation string
		require.NoError(t, tx.QueryRowContext(ctx, `SHOW transaction_read_only`).Scan(&readonly))
		require.NoError(t, tx.QueryRowContext(ctx, `SHOW transaction_isolation`).Scan(&isolation))
		require.Equal(t, "on", readonly)
		require.Equal(t, "repeatable read", isolation)
		done := make(chan error, 1)
		go func() {
			_, e := db.ExecContext(ctx, `UPDATE snapshot_rows SET v=2 WHERE k='stable'; INSERT INTO snapshot_rows VALUES('later',3); INSERT INTO files VALUES('local','objects/later','application/octet-stream',5,'ready')`)
			done <- e
		}()
		select {
		case e := <-done:
			require.NoError(t, e)
		case <-ctx.Done():
			t.Fatal("writer blocked by snapshot")
		}
		var count, value int
		require.NoError(t, tx.QueryRowContext(ctx, `SELECT count(*),sum(v) FROM snapshot_rows`).Scan(&count, &value))
		require.Equal(t, 1, count)
		require.Equal(t, 1, value)
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),sum(v) FROM snapshot_rows`).Scan(&count, &value))
		require.Equal(t, 2, count)
		require.Equal(t, 5, value)
		objects, e := SnapshotObjects(ctx, tx)
		require.NoError(t, e)
		require.Len(t, objects, 1)
		require.Equal(t, "objects/old", objects[0].Key)
		live, e := SnapshotObjects(ctx, db)
		require.NoError(t, e)
		require.Len(t, live, 2)
		reader, e := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		require.NoError(t, e)
		defer reader.Rollback()
		_, e = reader.ExecContext(ctx, `SET TRANSACTION SNAPSHOT `+pq.QuoteLiteral(snapshot.ID))
		require.NoError(t, e)
		require.NoError(t, reader.QueryRowContext(ctx, `SELECT count(*),sum(v) FROM snapshot_rows`).Scan(&count, &value))
		require.Equal(t, 1, count)
		require.Equal(t, 1, value)
		raw, e := json.Marshal(map[string]string{"snapshot": snapshot.ID, "schema": schema})
		require.NoError(t, e)
		require.NoError(t, os.WriteFile("/tmp/p153-request.json", raw, 0600))
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for {
			if ack, e := os.ReadFile("/tmp/p153-ack"); e == nil {
				require.Equal(t, "native-restored-old-view", string(ack))
				return nil
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	require.NoError(t, err)
	reader, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	require.NoError(t, err)
	defer reader.Rollback()
	_, err = reader.ExecContext(ctx, `SET TRANSACTION SNAPSHOT `+pq.QuoteLiteral(token))
	require.Error(t, err, "export token must expire with exporter transaction")
}

func TestExportedSnapshotErrorCancellationAndReadonly(t *testing.T) {
	db, _ := snapshotDB(t)
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	want := errors.New("consumer failed")
	require.ErrorIs(t, WithExportedSnapshot(ctx, db, func(context.Context, *sql.Tx, ExportedSnapshot) error { return want }), want)
	stopped, stop := context.WithCancel(ctx)
	require.ErrorIs(t, WithExportedSnapshot(stopped, db, func(context.Context, *sql.Tx, ExportedSnapshot) error { stop(); return nil }), context.Canceled)
	require.NoError(t, db.PingContext(ctx), "cancel/error must return the only pool connection")
	err := WithExportedSnapshot(ctx, db, func(ctx context.Context, tx *sql.Tx, _ ExportedSnapshot) error {
		_, e := tx.ExecContext(ctx, `UPDATE snapshot_rows SET v=99`)
		require.Error(t, e, "exporter must not write")
		return e
	})
	require.Error(t, err)
	var value int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT v FROM snapshot_rows WHERE k='stable'`).Scan(&value))
	require.Equal(t, 1, value)
}
