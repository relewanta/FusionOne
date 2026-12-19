package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"sort"
	"time"
)

// A bounded session lock serializes the command. Storage I/O and its message
// transaction rely on durable intent/GC for crash recovery, not remote rollback.
func (r *Repository) WithSupportRequest(ctx context.Context, kind, id, key, fingerprint string, fn func(*Repository) error, validators ...func(*Repository) error) error {
	if key == "" {
		return fn(r)
	}
	parsed, err := uuid.Parse(key)
	if err != nil {
		return fmt.Errorf("invalid support request key")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	connection, err := r.conn.Conn(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()
	lockKey := kind + ":" + id + ":" + parsed.String()
	discard := func() { _ = connection.Raw(func(any) error { return driver.ErrBadConn }) }
	if _, err = connection.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, lockKey); err != nil {
		discard()
		return err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		var released bool
		if e := connection.QueryRowContext(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, lockKey).Scan(&released); e != nil || !released {
			discard()
		}
	}()
	bound := newRepository(r.conn, connection)
	for _, validate := range validators {
		if err := validate(bound); err != nil {
			return err
		}
	}
	previous, err := supportRequest(ctx, connection, kind, id, parsed.String(), fingerprint)
	if err != nil {
		return err
	}
	if previous > 0 {
		return nil
	}
	// All command SQL uses this checked-out connection. Nested atomic operations
	// start a transaction on it, avoiding pool exhaustion even with max-open=1.
	return fn(bound)
}
func (r *Repository) StageSupportFile(ctx context.Context, f *File, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO files(id,original_filename,mime_type,size,storage_backend,storage_key,created_at,support_state,staged_until) VALUES($1,$2,$3,$4,$5,$6,$7,'staged',$8)`, f.ID, f.OriginalFilename, f.MimeType, f.Size, f.StorageBackend, f.StorageKey, now.UTC(), now.UTC().Add(15*time.Minute))
	return err
}
func (r *Repository) ReadySupportFile(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE files SET support_state='ready' WHERE id=$1 AND support_state='staged'`, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("staged attachment unavailable")
	}
	return nil
}

// RemoveUnreferencedSupportFile holds the row lock over remote deletion. Message
// attachment and backup pin both acquire the same lock before claiming the file.
// A timeout/error keeps the journal for retry; cancellation compensation must use
// a fresh bounded context, as a message may already have committed in PostgreSQL.
func (r *Repository) RemoveUnreferencedSupportFile(ctx context.Context, id string, expiredBefore *time.Time, remove func(File) error) (bool, error) {
	removed := false
	err := r.WithMediaGC(ctx, func(ctx context.Context, bound *Repository) error {
		// SQL statements and storage still receive the bounded caller context.
		// BEGIN must not inherit asynchronous cancellation: database/sql can
		// otherwise rollback/discard the session while remove is still doing I/O,
		// releasing the GC lease before physical deletion has returned.
		// WithTx rolls back synchronously on return; the outer session lease then
		// unlocks (or discards the connection) after that rollback/commit finishes.
		return bound.WithTx(context.WithoutCancel(ctx), func(tx *Repository) error {
			var f File
			err := tx.db.QueryRowContext(ctx, `SELECT id,original_filename,mime_type,size,storage_backend,storage_key,created_at FROM files f
   WHERE id=$1 AND support_state IN ('staged','ready') AND ($2::timestamptz IS NULL OR staged_until<=$2)
   AND NOT EXISTS(SELECT 1 FROM ticket_messages m WHERE m.media_file_id=f.id)
   AND backup_hold_count=0 AND NOT EXISTS(SELECT 1 FROM support_file_backup_holds h WHERE h.file_id=f.id)
   FOR UPDATE SKIP LOCKED`, id, expiredBefore).Scan(&f.ID, &f.OriginalFilename, &f.MimeType, &f.Size, &f.StorageBackend, &f.StorageKey, &f.CreatedAt)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if err = remove(f); err != nil {
				return err
			}
			_, err = tx.db.ExecContext(ctx, `DELETE FROM files WHERE id=$1`, id)
			if err == nil {
				removed = true
			}
			return err
		})
	})
	return removed, err
}
func (r *Repository) ExpiredSupportFiles(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT f.id FROM files f WHERE support_state IN ('staged','ready') AND staged_until<=$1 AND NOT EXISTS(SELECT 1 FROM ticket_messages m WHERE m.media_file_id=f.id) AND backup_hold_count=0 AND NOT EXISTS(SELECT 1 FROM support_file_backup_holds h WHERE h.file_id=f.id) ORDER BY staged_until,id LIMIT 100`, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (r *Repository) HoldSupportFiles(ctx context.Context, backup uuid.UUID, ids []string) error {
	if backup == uuid.Nil || len(ids) == 0 || len(ids) > 1000 {
		return fmt.Errorf("invalid support backup hold")
	}
	ids = append([]string(nil), ids...)
	sort.Strings(ids)
	return r.WithTx(ctx, func(tx *Repository) error {
		rows, err := tx.db.QueryContext(ctx, `SELECT id FROM files WHERE id=ANY($1) AND support_state IN ('ready','attached') ORDER BY id FOR UPDATE`, pq.Array(ids))
		if err != nil {
			return err
		}
		found := map[string]bool{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			found[id] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !found[id] {
				return fmt.Errorf("backup attachment unavailable")
			}
		}
		_, err = tx.db.ExecContext(ctx, `INSERT INTO support_file_backup_holds(backup_id,file_id) SELECT $1,unnest($2::text[]) ON CONFLICT DO NOTHING`, backup, pq.Array(ids))
		if err != nil {
			return err
		}
		return nil
	})
}
func (r *Repository) ReleaseSupportFiles(ctx context.Context, backup uuid.UUID) error {
	if backup == uuid.Nil {
		return fmt.Errorf("invalid support backup hold")
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		rows, err := tx.db.QueryContext(ctx, `SELECT f.id FROM files f JOIN support_file_backup_holds h ON h.file_id=f.id WHERE h.backup_id=$1 ORDER BY f.id FOR UPDATE OF f`, backup)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if _, err = tx.db.ExecContext(ctx, `DELETE FROM support_file_backup_holds WHERE backup_id=$1`, backup); err != nil {
			return err
		}
		return nil
	})
}
