package repository

import (
	"context"
	"database/sql"
	"time"
)

type File struct {
	ID               string
	OriginalFilename string
	MimeType         string
	Size             int64
	StorageBackend   string
	StorageKey       string
	CreatedAt        time.Time
}

type FileRepository interface {
	Create(ctx context.Context, f *File) error
	GetByID(ctx context.Context, id string) (*File, error)
	GetOldFiles(ctx context.Context, days int) ([]File, error)
	GetTotalSize(ctx context.Context) (int64, error)
	GetOldestFiles(ctx context.Context) ([]File, error)
	Delete(ctx context.Context, id string) error
}

type fileRepo struct {
	db DBTX
}

func (r *fileRepo) Create(ctx context.Context, f *File) error {
	_, err := r.db.ExecContext(ctx,
		"INSERT INTO files (id, original_filename, mime_type, size, storage_backend, storage_key, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		f.ID, f.OriginalFilename, f.MimeType, f.Size, f.StorageBackend, f.StorageKey, time.Now().UTC(),
	)
	return err
}

func (r *fileRepo) GetByID(ctx context.Context, id string) (*File, error) {
	var f File
	err := r.db.QueryRowContext(ctx,
		"SELECT id, original_filename, mime_type, size, storage_backend, storage_key, created_at FROM files WHERE id = $1",
		id,
	).Scan(&f.ID, &f.OriginalFilename, &f.MimeType, &f.Size, &f.StorageBackend, &f.StorageKey, &f.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (r *fileRepo) GetOldFiles(ctx context.Context, days int) ([]File, error) {
	query := `SELECT id, original_filename, mime_type, size, storage_backend, storage_key, created_at 
	          FROM files WHERE created_at < NOW() - INTERVAL '1 day' * $1`
	rows, err := r.db.QueryContext(ctx, query, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.OriginalFilename, &f.MimeType, &f.Size, &f.StorageBackend, &f.StorageKey, &f.CreatedAt); err == nil {
			list = append(list, f)
		}
	}
	return list, rows.Err()
}

func (r *fileRepo) GetTotalSize(ctx context.Context) (int64, error) {
	var total sql.NullInt64
	err := r.db.QueryRowContext(ctx, "SELECT SUM(size) FROM files").Scan(&total)
	return total.Int64, err
}

func (r *fileRepo) GetOldestFiles(ctx context.Context) ([]File, error) {
	query := `SELECT id, original_filename, mime_type, size, storage_backend, storage_key, created_at 
	          FROM files ORDER BY created_at ASC`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.OriginalFilename, &f.MimeType, &f.Size, &f.StorageBackend, &f.StorageKey, &f.CreatedAt); err == nil {
			list = append(list, f)
		}
	}
	return list, rows.Err()
}

func (r *fileRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM files WHERE id = $1", id)
	return err
}
