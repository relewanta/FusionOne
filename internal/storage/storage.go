package storage

import (
	"context"
	"io"
)

type Storage interface {
	UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) (string, error)
	// SEC-12: Добавлен параметр disposition для формирования безопасного URL скачивания
	GetFileURL(ctx context.Context, objectName string, disposition string) (string, error)
	DeleteFile(ctx context.Context, objectName string) error
}
