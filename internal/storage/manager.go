package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"remnawave-fusion/internal/config"
)

type Manager struct {
	local *LocalStorage
}

func (m *Manager) OpenLocalFile(ctx context.Context, key string) (*os.File, error) {
	if m == nil || m.local == nil {
		return nil, fmt.Errorf("local storage is not configured")
	}
	return m.local.Open(ctx, key)
}

func NewManager(cfg *config.Config) (*Manager, error) {
	local, err := NewLocalStorage("data/uploads")
	if err != nil {
		return nil, err
	}
	return &Manager{local: local}, nil
}

func (m *Manager) UploadFile(ctx context.Context, backend, objectName string, reader io.Reader, objectSize int64, contentType string) (string, error) {
	if backend != "local" && backend != "" {
		return "", fmt.Errorf("unsupported storage backend")
	}
	return m.local.UploadFile(ctx, objectName, reader, objectSize, contentType)
}

func (m *Manager) GetFileURL(ctx context.Context, backend, objectName string, disposition string) (string, error) {
	if backend != "local" && backend != "" {
		return "", fmt.Errorf("unsupported storage backend")
	}
	return m.local.GetFileURL(ctx, objectName, disposition)
}

func (m *Manager) DeleteFile(ctx context.Context, backend, objectName string) error {
	if backend != "local" && backend != "" {
		return fmt.Errorf("unsupported storage backend")
	}
	return m.local.DeleteFile(ctx, objectName)
}

// OpenFile proxies protected guide media from local storage.
func (m *Manager) OpenFile(ctx context.Context, backend, key string) (io.ReadSeekCloser, error) {
	if m == nil {
		return nil, fmt.Errorf("storage is not configured")
	}
	if backend != "local" && backend != "" {
		return nil, fmt.Errorf("unsupported storage backend")
	}
	return m.OpenLocalFile(ctx, key)
}
