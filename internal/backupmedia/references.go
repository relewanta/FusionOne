package backupmedia

import (
	"context"
	"errors"
)

// SnapshotMediaObjects enumerates immutable local media from the
// caller's protected exported-snapshot transaction. Each backend gets its own V1
// archive and hash index. Staged upload intents have no promised object bytes.
// A missing/unknown backend, conflicting reference or missing byte must abort
// the backup; no partial index can be published as a complete snapshot.
func SnapshotMediaObjects(ctx context.Context, db snapshotQueryer) (map[string][]Object, error) {
	// Select the installed layout within the same protected snapshot. No startup
	// DDL or legacy-table fallback is permitted for a canonical database.
	layout, err := db.QueryContext(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='files' AND column_name='object_ref')`)
	if err != nil {
		return nil, err
	}
	var canonical bool
	if !layout.Next() {
		err = layout.Err()
		layout.Close()
		if err == nil {
			err = errors.New("missing media schema layout")
		}
		return nil, err
	}
	err = layout.Scan(&canonical)
	layout.Close()
	if err != nil {
		return nil, err
	}
	query := `SELECT CASE WHEN storage_backend='' THEN 'local' ELSE storage_backend END AS backend, storage_key,mime_type,size,'' AS content_hash FROM files WHERE support_state<>'staged'
 UNION ALL SELECT storage_backend,storage_key,mime_type,size,'' FROM guide_images WHERE purged_at IS NULL ORDER BY 1,2`
	if canonical {
		query = `SELECT backend,storage_key,mime_type,size,content_hash FROM (
 SELECT 'local'::text AS backend,object_ref AS storage_key,mime_type,size_bytes AS size,content_hash FROM files WHERE state='attached'
 UNION ALL SELECT storage_backend,storage_key,mime_type,size,'' FROM guide_images WHERE purged_at IS NULL
 ) media ORDER BY backend,storage_key`
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]Object{"local": {}}
	seen := map[string]Object{}
	for rows.Next() {
		var backend string
		var object Object
		if err = rows.Scan(&backend, &object.Key, &object.MIME, &object.Size, &object.SHA256); err != nil {
			return nil, err
		}
		if backend != "local" || !validKey(object.Key) || object.Size < 0 {
			return nil, errors.New("invalid snapshot media reference")
		}
		identity := backend + "/" + object.Key
		if old, ok := seen[identity]; ok {
			if old.Size != object.Size || old.MIME != object.MIME || old.SHA256 != object.SHA256 {
				return nil, errors.New("conflicting snapshot media references")
			}
			continue
		}
		seen[identity] = object
		result[backend] = append(result[backend], object)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
