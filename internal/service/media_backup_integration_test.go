package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	"remnawave-fusion/internal/backupmedia"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/mediaguard"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/testutil"
	"testing"
	"time"
)

func mediaLeaseLab(t *testing.T) (*sql.DB, *sql.DB, *sql.DB) {
	t.Helper()
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("owned PostgreSQL required")
	}
	require.Equal(t, "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3", os.Getenv("INTEGRATION_DATABASE_URL"))
	observer := testutil.Postgres(t)
	var schema string
	require.NoError(t, observer.QueryRow(`SELECT current_schema()`).Scan(&schema))
	open := func() *sql.DB {
		u, e := url.Parse(os.Getenv("INTEGRATION_DATABASE_URL"))
		require.NoError(t, e)
		q := u.Query()
		q.Set("search_path", schema+",public")
		u.RawQuery = q.Encode()
		db, e := sql.Open("postgres", u.String())
		require.NoError(t, e)
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		return db
	}
	return observer, open(), open()
}

func waitMediaLock(t *testing.T, ctx context.Context, db *sql.DB, granted bool) {
	t.Helper()
	for {
		var count int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND objid=$1 AND granted=$2`, mediaguard.Key, granted).Scan(&count))
		if count > 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("media lock state not reached")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestMediaBackupWaitsForGCCommitBeforeSnapshot(t *testing.T) {
	observer, gc, backup := mediaLeaseLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repo := repository.New(gc)
	f := &repository.File{ID: uuid.NewString(), StorageBackend: "local", StorageKey: "support/old", Size: 3, MimeType: "application/octet-stream"}
	require.NoError(t, repo.StageSupportFile(ctx, f, time.Now().Add(-time.Hour)))
	require.NoError(t, repo.ReadySupportFile(ctx, f.ID))
	deleting, release := make(chan struct{}), make(chan struct{})
	gcDone := make(chan error, 1)
	go func() {
		_, e := repo.RemoveUnreferencedSupportFile(ctx, f.ID, nil, func(repository.File) error {
			close(deleting)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		gcDone <- e
	}()
	<-deleting
	backupDone := make(chan error, 1)
	go func() {
		backupDone <- backupmedia.WithProtectedSnapshot(ctx, backup, func(ctx context.Context, tx *sql.Tx, _ backupmedia.ExportedSnapshot) error {
			var n int
			if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM files WHERE id=$1`, f.ID).Scan(&n); e != nil {
				return e
			}
			if n != 0 {
				return errors.New("snapshot predates completed physical GC")
			}
			return nil
		})
	}()
	waitMediaLock(t, ctx, observer, false)
	close(release)
	require.NoError(t, <-gcDone)
	require.NoError(t, <-backupDone)
	require.NoError(t, backup.PingContext(ctx))
	require.NoError(t, gc.PingContext(ctx))
}

func TestMediaBackupBlocksActualGuideAndSupportGC(t *testing.T) {
	for _, kind := range []string{"guide", "support"} {
		t.Run(kind, func(t *testing.T) {
			observer, gc, backup := mediaLeaseLab(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			t.Chdir(t.TempDir())
			manager, e := storage.NewManager(&config.Config{})
			require.NoError(t, e)
			repo := repository.New(gc)
			id := uuid.NewString()
			key := "support/" + id
			data := []byte("immutable")
			_, e = manager.UploadFile(ctx, "local", key, bytes.NewReader(data), int64(len(data)), "image/png")
			require.NoError(t, e)
			if kind == "support" {
				f := &repository.File{ID: id, StorageBackend: "local", StorageKey: key, Size: int64(len(data)), MimeType: "image/png"}
				require.NoError(t, repo.StageSupportFile(ctx, f, time.Now().Add(-time.Hour)))
				require.NoError(t, repo.ReadySupportFile(ctx, id))
			} else {
				_, e = gc.ExecContext(ctx, `INSERT INTO admin_users(id,login,password_hash,role) VALUES(1,'fixture','fixture','admin')`)
				require.NoError(t, e)
				require.NoError(t, repo.CreateGuideImage(ctx, &repository.GuideImage{ID: id, CreatedBy: 1, RequestHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Backend: "local", Key: key, Mime: "image/png", Size: int64(len(data)), OriginalSize: int64(len(data)), Width: 1, Height: 1}))
			}
			gcDone := make(chan error, 1)
			require.NoError(t, backupmedia.WithProtectedSnapshot(ctx, backup, func(ctx context.Context, tx *sql.Tx, _ backupmedia.ExportedSnapshot) error {
				go func() {
					if kind == "guide" {
						gcDone <- NewGuideImagesService(repo, manager).Delete(ctx, id)
					} else {
						_, err := repo.RemoveUnreferencedSupportFile(ctx, id, nil, func(f repository.File) error { return manager.DeleteFile(ctx, f.StorageBackend, f.StorageKey) })
						gcDone <- err
					}
				}()
				waitMediaLock(t, ctx, observer, false)
				file, err := manager.OpenFile(ctx, "local", key)
				if err != nil {
					return err
				}
				file.Close()
				var n int
				table, filter := "files", "id=$1"
				if kind == "guide" {
					table, filter = "guide_images", "id=$1 AND purged_at IS NULL"
				}
				if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE `+filter, id).Scan(&n); err != nil {
					return err
				}
				if n != 1 {
					return errors.New("snapshot lost protected reference")
				}
				return nil
			}))
			require.NoError(t, <-gcDone)
			_, e = manager.OpenFile(ctx, "local", key)
			require.Error(t, e)
			require.NoError(t, backup.PingContext(ctx))
			require.NoError(t, gc.PingContext(ctx))
		})
	}
}

func TestMediaBackupLeaseCancellationErrorAndSinglePoolSlot(t *testing.T) {
	observer, gc, backup := mediaLeaseLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.Error(t, backupmedia.WithProtectedSnapshot(context.Background(), backup, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error { return nil }))
	want := errors.New("copy failed")
	require.ErrorIs(t, backupmedia.WithProtectedSnapshot(ctx, backup, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error { return want }), want)
	require.NoError(t, backup.PingContext(ctx))
	// A failed/expired waiter must not leave an advisory lock in the pool.
	require.NoError(t, repository.New(gc).WithMediaGC(ctx, func(_ context.Context, _ *repository.Repository) error {
		expired, stop := context.WithTimeout(ctx, 100*time.Millisecond)
		defer stop()
		require.Error(t, backupmedia.WithProtectedSnapshot(expired, backup, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error {
			t.Error("expired lease invoked")
			return nil
		}))
		return nil
	}))
	require.NoError(t, backupmedia.WithProtectedSnapshot(ctx, backup, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error { return nil }))
	var n int
	require.NoError(t, observer.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND objid=$1`, mediaguard.Key).Scan(&n))
	require.Zero(t, n)
	// The same checked-out GC connection runs both nested metadata transactions.
	require.NoError(t, repository.New(gc).WithMediaGC(ctx, func(ctx context.Context, bound *repository.Repository) error {
		return bound.WithMediaGC(ctx, func(ctx context.Context, nested *repository.Repository) error {
			return nested.WithTx(ctx, func(_ *repository.Repository) error { return nil })
		})
	}))
}

func TestMediaBackupCancellationKeepsLeaseThroughPhysicalIO(t *testing.T) {
	observer, gc, backup := mediaLeaseLab(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deleting, stopGC := context.WithCancel(ctx)
	repo := repository.New(gc)
	f := &repository.File{ID: uuid.NewString(), StorageBackend: "local", StorageKey: "support/slow", Size: 3, MimeType: "application/octet-stream"}
	require.NoError(t, repo.StageSupportFile(ctx, f, time.Now().Add(-time.Hour)))
	require.NoError(t, repo.ReadySupportFile(ctx, f.ID))
	active, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	gcDone := make(chan error, 1)
	go func() {
		_, e := repo.RemoveUnreferencedSupportFile(deleting, f.ID, nil, func(repository.File) error {
			stopGC()
			close(active)
			<-release
			return context.Canceled
		})
		gcDone <- e
	}()
	<-active
	backupDone := make(chan error, 1)
	go func() {
		backupDone <- backupmedia.WithProtectedSnapshot(ctx, backup, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error { return nil })
	}()
	waitMediaLock(t, ctx, observer, false)
	close(release)
	require.Error(t, <-gcDone)
	require.NoError(t, <-backupDone)
	require.NoError(t, gc.PingContext(ctx))
}
